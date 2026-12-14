package controller

import (
	"context"
	"crypto/subtle"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

// Educates' kinds a claim's admission reads. A workshop namespace is named
// after its WorkshopEnvironment, and a session's claim after its
// WorkshopSession.
var (
	workshopEnvironmentGVK = schema.GroupVersionKind{
		Group: "training.educates.dev", Version: "v1beta1", Kind: "WorkshopEnvironment",
	}
	workshopSessionGVK = schema.GroupVersionKind{
		Group: "training.educates.dev", Version: "v1beta1", Kind: "WorkshopSession",
	}
)

// recheckRefused is how often a claim its checks refuse is checked again,
// beside the changes to its pool, session, environment and namespace that
// check it at once.
const recheckRefused = time.Minute

// actionAuthorize is the action of the events on a claim its checks refuse.
const actionAuthorize = "Authorize"

// +kubebuilder:rbac:groups=training.educates.dev,resources=workshopenvironments;workshopsessions,verbs=get;list;watch
// +kubebuilder:rbac:groups="",resources=namespaces,verbs=get;list;watch

// authorize checks, in order, that a claim is a live session's and that
// its pool admits it. It returns the claim's pool when the claim may bind
// a cluster pod, and the claim's Authorized condition either way.
func (r *ClusterClaimReconciler) authorize(ctx context.Context, claim *clusterpoolv1alpha1.ClusterClaim) (
	*clusterpoolv1alpha1.ClusterPool, *metav1.Condition, error) {
	if refusal, err := r.checkSession(ctx, claim); refusal != nil || err != nil {
		return nil, refusal, err
	}

	pool := &clusterpoolv1alpha1.ClusterPool{}
	err := r.Get(ctx, types.NamespacedName{Name: claim.Spec.Pool}, pool)
	switch {
	case apierrors.IsNotFound(err):
		return nil, refused(clusterpoolv1alpha1.ClusterClaimReasonPoolNotFound,
			"The cluster pool %s does not exist.", claim.Spec.Pool), nil
	case err != nil:
		return nil, nil, fmt.Errorf("read the cluster pool %s: %w", claim.Spec.Pool, err)
	case !pool.DeletionTimestamp.IsZero():
		return nil, refused(clusterpoolv1alpha1.ClusterClaimReasonPoolNotFound,
			"The cluster pool %s is being deleted.", claim.Spec.Pool), nil
	}

	if refusal, err := r.checkPoolAuthorization(ctx, claim, pool); refusal != nil || err != nil {
		return nil, refusal, err
	}
	return pool, authorizedCondition(claim), nil
}

// checkPoolAuthorization refuses a claim its pool's claim authorization
// does not admit, returning the Authorized condition saying why: one whose
// namespace's labels the pool's namespace selector does not match, or that
// does not present the pool's shared secret.
func (r *ClusterClaimReconciler) checkPoolAuthorization(ctx context.Context, claim *clusterpoolv1alpha1.ClusterClaim,
	pool *clusterpoolv1alpha1.ClusterPool) (*metav1.Condition, error) {
	authorization := pool.Spec.ClaimAuthorization
	if authorization == nil {
		return nil, nil
	}

	if authorization.NamespaceSelector != nil {
		selector, err := metav1.LabelSelectorAsSelector(authorization.NamespaceSelector)
		if err != nil {
			return refused(clusterpoolv1alpha1.ClusterClaimReasonAwaitingAuthorization,
				"The cluster pool %s's namespace selector is not valid: %v.", pool.Name, err), nil
		}
		namespace := &corev1.Namespace{}
		if err := r.Get(ctx, types.NamespacedName{Name: claim.Namespace}, namespace); err != nil {
			return nil, fmt.Errorf("read the namespace %s: %w", claim.Namespace, err)
		}
		if !selector.Matches(labels.Set(namespace.Labels)) {
			return refused(clusterpoolv1alpha1.ClusterClaimReasonAwaitingAuthorization,
				"The labels of the namespace %s do not match the cluster pool %s's namespace selector.",
				claim.Namespace, pool.Name), nil
		}
	}

	if authorization.SharedSecret != "" && !presentsSharedSecret(claim, authorization.SharedSecret) {
		return refused(clusterpoolv1alpha1.ClusterClaimReasonAwaitingAuthorization,
			"The claim does not present the shared secret the cluster pool %s asks for.", pool.Name), nil
	}
	return nil, nil
}

// presentsSharedSecret reports whether a claim presents a shared secret,
// comparing in constant time so the time taken tells nothing of it.
func presentsSharedSecret(claim *clusterpoolv1alpha1.ClusterClaim, secret string) bool {
	var presented string
	if claim.Spec.ClaimAuthorization != nil {
		presented = claim.Spec.ClaimAuthorization.SharedSecret
	}
	return subtle.ConstantTimeCompare([]byte(presented), []byte(secret)) == 1
}

// checkSession refuses a claim that is not a live session's, returning the
// Authorized condition saying why. A live session's claim is in a workshop
// namespace, whose WorkshopEnvironment of the same name is not being
// deleted, and is named after a WorkshopSession of that environment that is
// not being deleted. A namespace holds one claim of a name, so a session
// holds at most one claim.
func (r *ClusterClaimReconciler) checkSession(ctx context.Context, claim *clusterpoolv1alpha1.ClusterClaim) (*metav1.Condition, error) {
	environment, err := r.readEducates(ctx, workshopEnvironmentGVK, claim.Namespace)
	switch {
	case err != nil:
		return nil, err
	case environment == nil:
		return refused(clusterpoolv1alpha1.ClusterClaimReasonNotASession,
			"The namespace %s is not a workshop namespace: no WorkshopEnvironment of its name exists.", claim.Namespace), nil
	case environment.GetDeletionTimestamp() != nil:
		return refused(clusterpoolv1alpha1.ClusterClaimReasonNotASession,
			"The WorkshopEnvironment %s is being deleted.", claim.Namespace), nil
	}

	session, err := r.readEducates(ctx, workshopSessionGVK, claim.Name)
	switch {
	case err != nil:
		return nil, err
	case session == nil:
		return refused(clusterpoolv1alpha1.ClusterClaimReasonNotASession,
			"The claim is named after no WorkshopSession: no WorkshopSession %s exists.", claim.Name), nil
	case sessionEnvironment(session) != claim.Namespace:
		return refused(clusterpoolv1alpha1.ClusterClaimReasonNotASession,
			"The WorkshopSession %s is a session of the WorkshopEnvironment %s, not of %s.",
			claim.Name, sessionEnvironment(session), claim.Namespace), nil
	case session.GetDeletionTimestamp() != nil:
		return refused(clusterpoolv1alpha1.ClusterClaimReasonNotASession,
			"The WorkshopSession %s is being deleted.", claim.Name), nil
	}
	return nil, nil
}

// sessionEnvironment returns the name of a WorkshopSession's
// WorkshopEnvironment, which names its workshop namespace.
func sessionEnvironment(session *unstructured.Unstructured) string {
	name, _, _ := unstructured.NestedString(session.Object, "spec", "environment", "name")
	return name
}

// readEducates reads an Educates object, cluster-scoped, from the API
// server, or returns nil when there is none of its name.
func (r *ClusterClaimReconciler) readEducates(ctx context.Context, gvk schema.GroupVersionKind, name string) (*unstructured.Unstructured, error) {
	obj := educatesObject(gvk)
	if err := r.Get(ctx, types.NamespacedName{Name: name}, obj); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read the %s %s: %w", gvk.Kind, name, err)
	}
	return obj, nil
}

// educatesObject returns an empty Educates object of a kind.
func educatesObject(gvk schema.GroupVersionKind) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(gvk)
	return obj
}

// refused returns a claim's Authorized condition when a check refuses it.
func refused(reason, format string, args ...any) *metav1.Condition {
	return &metav1.Condition{
		Type:    clusterpoolv1alpha1.ClusterClaimConditionAuthorized,
		Status:  metav1.ConditionFalse,
		Reason:  reason,
		Message: fmt.Sprintf(format, args...),
	}
}

// authorizedCondition returns a claim's Authorized condition when every
// check admits it. A bound claim keeps it: the checks apply before binding.
func authorizedCondition(claim *clusterpoolv1alpha1.ClusterClaim) *metav1.Condition {
	return &metav1.Condition{
		Type:   clusterpoolv1alpha1.ClusterClaimConditionAuthorized,
		Status: metav1.ConditionTrue,
		Reason: clusterpoolv1alpha1.ClusterClaimReasonAuthorized,
		Message: fmt.Sprintf("The claim is a live session's, and the cluster pool %s admits it.",
			claim.Spec.Pool),
	}
}

// recordAuthorization records an event on a claim its checks refuse, once
// for each reason they refuse it for in turn.
func (r *ClusterClaimReconciler) recordAuthorization(claim *clusterpoolv1alpha1.ClusterClaim, previous, authorized *metav1.Condition) {
	if authorized.Status == metav1.ConditionTrue || (previous != nil && previous.Reason == authorized.Reason) {
		return
	}
	r.Recorder.Eventf(claim, nil, corev1.EventTypeWarning, authorized.Reason, actionAuthorize, authorized.Message)
}

// recheck returns when a claim is next reconciled: after recheckRefused
// when its checks refuse it, and otherwise only on a change.
func recheck(authorized *metav1.Condition) ctrl.Result {
	if authorized.Status == metav1.ConditionTrue {
		return ctrl.Result{}
	}
	return ctrl.Result{RequeueAfter: recheckRefused}
}

// claimsInNamespace maps a namespace, or the WorkshopEnvironment of its
// name, to the claims waiting in it, since a change to either may admit
// them.
func (r *ClusterClaimReconciler) claimsInNamespace(ctx context.Context, obj client.Object) []reconcile.Request {
	list := &clusterpoolv1alpha1.ClusterClaimList{}
	if err := r.List(ctx, list, client.InNamespace(obj.GetName())); err != nil {
		ctrl.LoggerFrom(ctx).Error(err, "list the claims waiting in a namespace", "namespace", obj.GetName())
		return nil
	}
	var requests []reconcile.Request
	for _, claim := range list.Items {
		if claim.Status.Phase == "" || claim.Status.Phase == clusterpoolv1alpha1.ClusterClaimPending {
			requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&claim)})
		}
	}
	return requests
}

// claimOfWorkshopSession maps a WorkshopSession to the claim named after it
// in its WorkshopEnvironment's workshop namespace, since a session made,
// or being deleted, changes whether its claim is admitted.
func claimOfWorkshopSession(_ context.Context, obj client.Object) []reconcile.Request {
	session, ok := obj.(*unstructured.Unstructured)
	if !ok || sessionEnvironment(session) == "" {
		return nil
	}
	return []reconcile.Request{{NamespacedName: types.NamespacedName{
		Namespace: sessionEnvironment(session), Name: session.GetName(),
	}}}
}
