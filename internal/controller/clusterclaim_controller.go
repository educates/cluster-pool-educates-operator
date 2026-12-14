package controller

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/events"
	"k8s.io/client-go/util/retry"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

// claimPoolField indexes the claims by the pool they name.
const claimPoolField = "spec.pool"

// The action of the events on a claim about its binding, and the reason of
// the one on its becoming ready, whose action is actionReady.
const (
	actionBind            = "Bind"
	claimEventReasonReady = "Ready"
)

// claimWorkers is how many claims are reconciled at once.
const claimWorkers = 4

// ClusterClaimReconciler binds each claim to a cluster pod of its pool, and
// once that pod is ready writes the claim's Secret.
type ClusterClaimReconciler struct {
	client.Client

	// APIReader reads the claims' Secrets from the API server: the operator
	// caches Secrets only in the cluster pods' namespace, and a claim's is
	// in the claim's.
	APIReader client.Reader

	// Recorder records events on the claims.
	Recorder events.EventRecorder

	// ReleaseTimeout bounds how long a claim being deleted waits for its
	// cluster pod to go before it goes anyway.
	ReleaseTimeout time.Duration

	// pods reads, creates and binds the cluster pods.
	pods *clusterPods
}

// +kubebuilder:rbac:groups=clusterpool.operators.educates.dev,resources=clusterclaims,verbs=get;list;watch
// +kubebuilder:rbac:groups=clusterpool.operators.educates.dev,resources=clusterclaims/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=clusterpool.operators.educates.dev,resources=clusterclaims/finalizers,verbs=update

// A claim's Secret is in the claim's namespace, a workshop namespace not
// known in advance, so the grant on Secrets is cluster-wide.
// +kubebuilder:rbac:groups="",resources=secrets,verbs=get;create

func (r *ClusterClaimReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	claim := &clusterpoolv1alpha1.ClusterClaim{}
	if err := r.Get(ctx, req.NamespacedName, claim); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !claim.DeletionTimestamp.IsZero() {
		return r.release(ctx, claim)
	}
	if err := r.ensureReleaseFinalizer(ctx, claim); err != nil {
		return ctrl.Result{}, err
	}
	// A Failed claim stays so: it binds no other cluster pod.
	if claim.Status.Phase == clusterpoolv1alpha1.ClusterClaimFailed {
		return ctrl.Result{}, nil
	}

	// The cluster pod bound to the claim, binding one when none is and the
	// claim's checks admit it. A bound claim is not checked again. Losing a
	// race for a pod, to another claim or to the pod's own change, leaves
	// the claim to choose again among what is left. Each attempt first reads
	// the claim's binding from the pods, so one that bound a pod before it
	// failed is never followed by a second binding. A claim that lost the
	// cluster pod it had is Failed instead, when it may not bind another.
	observed := claimObservation{authorized: authorizedCondition(claim)}
	var failure *claimFailure
	err := retry.OnError(retry.DefaultRetry, lostRace, func() (err error) {
		if observed.pod, err = r.pods.boundTo(ctx, claim); observed.pod != nil || err != nil {
			return err
		}
		if failure, err = r.lostClusterPod(ctx, claim); failure != nil || err != nil {
			return err
		}
		var pool *clusterpoolv1alpha1.ClusterPool
		if pool, observed.authorized, err = r.authorize(ctx, claim); pool == nil || err != nil {
			observed.unbound = unboundCondition(clusterpoolv1alpha1.ClusterClaimReasonNotAuthorized,
				"The claim binds a cluster pod once it is authorized.")
			return err
		}
		observed.pod, observed.unbound, err = r.bindClusterPod(ctx, claim, pool)
		return err
	})
	if err != nil {
		return ctrl.Result{}, err
	}
	if failure != nil {
		return ctrl.Result{}, r.fail(ctx, claim, failure)
	}

	if observed.pod != nil {
		if err := r.pods.ensureNetworkPolicy(ctx, observed.pod); err != nil {
			return ctrl.Result{}, err
		}
		if observed.secretWritten, err = r.ensureSecret(ctx, claim, observed.pod); err != nil {
			return ctrl.Result{}, err
		}
	}

	if err := r.updateStatus(ctx, claim, observed); err != nil {
		return ctrl.Result{}, err
	}
	return recheck(observed.authorized), nil
}

// claimObservation is what a reconcile finds of a claim, which updateStatus
// mirrors in the claim's status.
type claimObservation struct {
	// pod is the cluster pod bound to the claim, or nil when none is.
	pod *corev1.Pod
	// authorized is the claim's Authorized condition.
	authorized *metav1.Condition
	// unbound is the claim's Bound condition when it is bound to no
	// cluster pod, saying why.
	unbound *metav1.Condition
	// secretWritten is set once the claim's Secret is written.
	secretWritten bool
}

// bindClusterPod binds an admitted claim to the unclaimed cluster pod of its
// pool nearest to ready, of those the pool keeps, or to a new one when it has
// none and is below its maximum. When it binds none, it returns the claim's
// Bound condition saying why.
func (r *ClusterClaimReconciler) bindClusterPod(ctx context.Context, claim *clusterpoolv1alpha1.ClusterClaim,
	pool *clusterpoolv1alpha1.ClusterPool) (*corev1.Pod, *metav1.Condition, error) {
	pods, _, err := r.pods.ofPool(ctx, pool)
	if err != nil {
		return nil, nil, err
	}
	now := time.Now()
	var candidate *corev1.Pod
	for i := range pods {
		if bindable(&pods[i], pool, now) && (candidate == nil || nearerToReady(&pods[i], candidate)) {
			candidate = &pods[i]
		}
	}
	if candidate != nil {
		if err := r.pods.writeBinding(ctx, candidate, claim); err != nil {
			return nil, nil, fmt.Errorf("bind the cluster pod %s: %w", candidate.Name, err)
		}
		return candidate, nil, nil
	}

	pod, err := r.pods.create(ctx, pool, bindingLabels(claim))
	if err != nil || pod != nil {
		return pod, nil, err
	}
	return nil, unboundCondition(clusterpoolv1alpha1.ClusterClaimReasonPoolFull, fmt.Sprintf(
		"The cluster pool %s has no unclaimed cluster pod to bind, and its maximum of %d leaves no room for another.",
		pool.Name, pool.Spec.Maximum)), nil
}

// bindable reports whether a claim may bind a cluster pod: it is unclaimed,
// and its pool keeps it. The pool retires a pod being deleted, one that
// failed, and an unclaimed one of an older template, so a claim never binds
// one of those, even before the pool deletes it.
func bindable(pod *corev1.Pod, pool *clusterpoolv1alpha1.ClusterPool, now time.Time) bool {
	return !isClaimed(pod) &&
		pod.DeletionTimestamp.IsZero() &&
		clusterPodFailure(pod, startupTimeout(pool), now) == "" &&
		pod.Labels[clusterpoolv1alpha1.LabelTemplateHash] == templateHash(pool.Spec.Template)
}

// ensureSecret writes a claim's Secret once its cluster pod is ready, never
// before, and reports whether it is written. The claimant's certificates are
// minted once: a claim whose Secret exists keeps it.
func (r *ClusterClaimReconciler) ensureSecret(ctx context.Context, claim *clusterpoolv1alpha1.ClusterClaim, pod *corev1.Pod) (bool, error) {
	existing, claims, err := r.readClaimSecret(ctx, claim)
	switch {
	case err != nil:
		return false, err
	case existing != nil && !claims:
		return false, fmt.Errorf("the Secret %s exists and is not the claim's", existing.Name)
	case existing != nil:
		return true, nil
	case !isReady(pod):
		return false, nil
	}

	cas, err := r.pods.readCAs(ctx, pod)
	if err != nil {
		return false, err
	}
	secret, err := claimSecret(claim, pod, cas)
	if err != nil {
		return false, err
	}
	if err := r.Create(ctx, secret); err != nil {
		return false, fmt.Errorf("create the Secret %s: %w", secret.Name, err)
	}
	return true, nil
}

// lostRace reports whether binding a pod failed because the pod changed,
// or went, since it was read.
func lostRace(err error) bool {
	return apierrors.IsConflict(err) || apierrors.IsNotFound(err)
}

// unboundCondition returns a claim's Bound condition when it is bound to no
// cluster pod.
func unboundCondition(reason, message string) *metav1.Condition {
	return &metav1.Condition{
		Type:    clusterpoolv1alpha1.ClusterClaimConditionBound,
		Status:  metav1.ConditionFalse,
		Reason:  reason,
		Message: message,
	}
}

// nearerToReady reports whether a cluster pod is nearer to ready than
// another: ready when the other is not, or else older, as a pod started
// earlier is the one further through its start.
func nearerToReady(pod, other *corev1.Pod) bool {
	if isReady(pod) != isReady(other) {
		return isReady(pod)
	}
	if !pod.CreationTimestamp.Equal(&other.CreationTimestamp) {
		return pod.CreationTimestamp.Before(&other.CreationTimestamp)
	}
	return pod.Name < other.Name
}

// updateStatus mirrors what a reconcile observed of a claim in its status:
// its Authorized condition, the cluster pod bound to it, or the Bound
// condition saying why none is, and whether its Secret is written. It
// records an event when its checks refuse it, when the binding changes and
// when the claim becomes ready.
func (r *ClusterClaimReconciler) updateStatus(ctx context.Context, claim *clusterpoolv1alpha1.ClusterClaim,
	observed claimObservation) error {
	original := claim.DeepCopy()

	status := &claim.Status
	status.ObservedGeneration = claim.Generation
	status.Phase, status.ClusterPod, status.SecretName = clusterpoolv1alpha1.ClusterClaimPending, "", ""
	bound := observed.unbound
	ready := metav1.Condition{
		Type:    clusterpoolv1alpha1.ClusterClaimConditionReady,
		Status:  metav1.ConditionFalse,
		Reason:  clusterpoolv1alpha1.ClusterClaimReasonNotBound,
		Message: "The claim is bound to no cluster pod yet.",
	}
	if observed.pod != nil {
		status.Phase, status.ClusterPod = clusterpoolv1alpha1.ClusterClaimBound, observed.pod.Name
		bound = &metav1.Condition{
			Type:    clusterpoolv1alpha1.ClusterClaimConditionBound,
			Status:  metav1.ConditionTrue,
			Reason:  clusterpoolv1alpha1.ClusterClaimReasonBound,
			Message: fmt.Sprintf("Bound to cluster pod %s.", observed.pod.Name),
		}
		ready.Reason = clusterpoolv1alpha1.ClusterClaimReasonStarting
		ready.Message = fmt.Sprintf("Cluster pod %s is starting.", observed.pod.Name)
	}
	if observed.secretWritten {
		status.Phase, status.SecretName = clusterpoolv1alpha1.ClusterClaimReady, claimSecretName(claim)
		ready.Status = metav1.ConditionTrue
		ready.Reason = clusterpoolv1alpha1.ClusterClaimReasonSecretWritten
		ready.Message = fmt.Sprintf("Cluster pod %s is ready, and the Secret %s holds what the claimant needs to use it.",
			observed.pod.Name, status.SecretName)
	}
	observed.authorized.ObservedGeneration = claim.Generation
	meta.SetStatusCondition(&status.Conditions, *observed.authorized)
	bound.ObservedGeneration, ready.ObservedGeneration = claim.Generation, claim.Generation
	meta.SetStatusCondition(&status.Conditions, *bound)
	meta.SetStatusCondition(&status.Conditions, ready)

	if equality.Semantic.DeepEqual(original.Status, claim.Status) {
		return nil
	}
	// The patch carries the resource version the claim was read at, so a
	// claim read from a cache that does not show its last change yet
	// conflicts, and records no event: each change of its status, and the
	// event for it, is recorded once, by the reconcile that read the claim
	// as it is. Its newer version, once in the cache, reconciles it again.
	patch := client.MergeFromWithOptions(original, client.MergeFromWithOptimisticLock{})
	if err := r.Status().Patch(ctx, claim, patch); err != nil {
		if apierrors.IsConflict(err) {
			return nil
		}
		return fmt.Errorf("update the status: %w", err)
	}

	r.recordAuthorization(claim, meta.FindStatusCondition(original.Status.Conditions, clusterpoolv1alpha1.ClusterClaimConditionAuthorized), observed.authorized)
	r.recordLostClusterPod(original, claim)
	// A claim its checks refuse has the refusal's event alone.
	previous := meta.FindStatusCondition(original.Status.Conditions, clusterpoolv1alpha1.ClusterClaimConditionBound)
	if bound.Reason != clusterpoolv1alpha1.ClusterClaimReasonNotAuthorized &&
		(previous == nil || previous.Reason != bound.Reason || original.Status.ClusterPod != status.ClusterPod) {
		r.recordBinding(claim, observed.pod, bound)
	}
	if observed.secretWritten && !meta.IsStatusConditionTrue(original.Status.Conditions, clusterpoolv1alpha1.ClusterClaimConditionReady) {
		r.Recorder.Eventf(claim, observed.pod, corev1.EventTypeNormal, claimEventReasonReady, actionReady,
			"Cluster pod %s is ready, and the Secret %s holds what the claimant needs to use it.", observed.pod.Name, status.SecretName)
	}
	return nil
}

// recordBinding records an event on a claim for a change of its binding.
func (r *ClusterClaimReconciler) recordBinding(claim *clusterpoolv1alpha1.ClusterClaim, pod *corev1.Pod, bound *metav1.Condition) {
	eventType := corev1.EventTypeWarning
	var related runtime.Object
	if pod != nil {
		eventType = corev1.EventTypeNormal
		related = pod
	}
	r.Recorder.Eventf(claim, related, eventType, bound.Reason, actionBind, bound.Message)
}

// SetupWithManager registers the reconciler, which watches the claims, the
// cluster pods bound to them, the pools and cluster pods a waiting claim
// waits for, and the namespaces and Educates objects its checks read.
func (r *ClusterClaimReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if err := mgr.GetFieldIndexer().IndexField(context.Background(), &clusterpoolv1alpha1.ClusterClaim{}, claimPoolField,
		func(obj client.Object) []string {
			return []string{obj.(*clusterpoolv1alpha1.ClusterClaim).Spec.Pool}
		}); err != nil {
		return fmt.Errorf("index the claims by pool: %w", err)
	}
	return ctrl.NewControllerManagedBy(mgr).
		For(&clusterpoolv1alpha1.ClusterClaim{}).
		Watches(&corev1.Pod{}, handler.EnqueueRequestsFromMapFunc(r.claimsOfClusterPod)).
		Watches(&clusterpoolv1alpha1.ClusterPool{}, handler.EnqueueRequestsFromMapFunc(r.claimsOfPool)).
		Watches(&corev1.Namespace{}, handler.EnqueueRequestsFromMapFunc(r.claimsInNamespace)).
		Watches(educatesObject(workshopEnvironmentGVK), handler.EnqueueRequestsFromMapFunc(r.claimsInNamespace)).
		Watches(educatesObject(workshopSessionGVK), handler.EnqueueRequestsFromMapFunc(claimOfWorkshopSession)).
		// Many sessions start together when a workshop opens, and each claim
		// mints keys once its pod is ready, so claims are reconciled side by
		// side. Binding is safe so: a claim binds a pod only at the version
		// it read, and pods are created under one lock.
		WithOptions(controller.Options{MaxConcurrentReconciles: claimWorkers}).
		Named("clusterclaim").
		Complete(r)
}

// claimsOfClusterPod maps a cluster pod to the claim bound to it and the
// claims waiting on its pool, since a pod created, freed or deleted may let
// one of them bind.
func (r *ClusterClaimReconciler) claimsOfClusterPod(ctx context.Context, obj client.Object) []reconcile.Request {
	poolName, ok := obj.GetLabels()[clusterpoolv1alpha1.LabelPool]
	if !ok {
		return nil
	}
	requests := r.waitingClaims(ctx, poolName)
	if binding, claimed := bindingOf(obj); claimed {
		requests = append(requests, reconcile.Request{NamespacedName: binding.claimKey()})
	}
	return requests
}

// claimsOfPool maps a pool to the claims waiting on it.
func (r *ClusterClaimReconciler) claimsOfPool(ctx context.Context, obj client.Object) []reconcile.Request {
	return r.waitingClaims(ctx, obj.GetName())
}

// waitingClaims returns the claims on a pool that are not bound yet.
func (r *ClusterClaimReconciler) waitingClaims(ctx context.Context, poolName string) []reconcile.Request {
	list := &clusterpoolv1alpha1.ClusterClaimList{}
	if err := r.List(ctx, list, client.MatchingFields{claimPoolField: poolName}); err != nil {
		ctrl.LoggerFrom(ctx).Error(err, "list the claims waiting on a pool", "pool", poolName)
		return nil
	}
	return pendingOf(list.Items)
}

// pendingOf returns the claims of a list that are not bound yet.
func pendingOf(claims []clusterpoolv1alpha1.ClusterClaim) []reconcile.Request {
	var requests []reconcile.Request
	for i := range claims {
		if phase := claims[i].Status.Phase; phase == "" || phase == clusterpoolv1alpha1.ClusterClaimPending {
			requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&claims[i])})
		}
	}
	return requests
}
