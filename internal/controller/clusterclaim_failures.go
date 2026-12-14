package controller

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

// actionFail is the action of the event on a claim that becomes Failed.
const actionFail = "Fail"

// claimFailure is why a claim bound to no cluster pod may bind none: it
// lost the cluster pod it had, and how.
type claimFailure struct {
	// settled is set when the claim needs nothing more: it is Failed
	// already, or going.
	settled bool

	reason, message string
	clusterPod      string
	// secretName names the claim's Secret, which it keeps, or is empty
	// when the claim has none.
	secretName string
}

// lostClusterPod reports why a claim bound to no cluster pod is Failed, or
// returns nil when the claim may bind one: it never had one, or the one it
// had went before the claim was ready. A claim whose Secret is written had
// a ready cluster pod, and its claimant may already hold the Secret's
// credentials, which are for that pod alone. A claim whose pool went took
// its cluster pod with it, ready or not.
//
// It first reads the claim again from the API server, into claim: the
// cache may not show yet that the claim is Failed, and a Failed claim binds
// nothing, not even from a pool made again under its pool's name.
func (r *ClusterClaimReconciler) lostClusterPod(ctx context.Context, claim *clusterpoolv1alpha1.ClusterClaim) (*claimFailure, error) {
	err := r.APIReader.Get(ctx, client.ObjectKeyFromObject(claim), claim)
	switch {
	case apierrors.IsNotFound(err):
		return &claimFailure{settled: true}, nil
	case err != nil:
		return nil, fmt.Errorf("read the claim: %w", err)
	case claim.Status.Phase == clusterpoolv1alpha1.ClusterClaimFailed || !claim.DeletionTimestamp.IsZero():
		return &claimFailure{settled: true}, nil
	}

	secret, err := r.claimSecretOf(ctx, claim)
	if err != nil {
		return nil, err
	}
	failure := &claimFailure{clusterPod: claim.Status.ClusterPod}
	if secret != nil {
		failure.clusterPod, failure.secretName = secret.Labels[clusterpoolv1alpha1.LabelClusterPod], secret.Name
	}
	if failure.clusterPod == "" {
		return nil, nil
	}

	// The pool is read from the API server: the garbage collector deletes a
	// pool's cluster pods once the pool is gone, which the cache may not
	// show yet.
	pool := &clusterpoolv1alpha1.ClusterPool{}
	err = r.APIReader.Get(ctx, types.NamespacedName{Name: claim.Spec.Pool}, pool)
	switch {
	case apierrors.IsNotFound(err) || err == nil && !pool.DeletionTimestamp.IsZero():
		failure.reason = clusterpoolv1alpha1.ClusterClaimReasonPoolDeleted
		failure.message = fmt.Sprintf("The cluster pool %s was deleted, and its cluster pod %s with it. "+
			"The claim binds no other.", claim.Spec.Pool, failure.clusterPod)
	case err != nil:
		return nil, err
	case secret != nil:
		failure.reason = clusterpoolv1alpha1.ClusterClaimReasonClusterPodFailed
		failure.message = fmt.Sprintf("Cluster pod %s failed after the claim was ready. The claim binds no other: "+
			"its claimant holds credentials for that pod alone, so only a new session repairs it.", failure.clusterPod)
	default:
		return nil, nil
	}
	return failure, nil
}

// claimSecretOf returns a claim's Secret, or nil when it has none.
func (r *ClusterClaimReconciler) claimSecretOf(ctx context.Context, claim *clusterpoolv1alpha1.ClusterClaim) (*corev1.Secret, error) {
	secret := &corev1.Secret{}
	err := r.APIReader.Get(ctx, types.NamespacedName{Namespace: claim.Namespace, Name: claimSecretName(claim)}, secret)
	switch {
	case apierrors.IsNotFound(err):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("read the Secret %s: %w", claimSecretName(claim), err)
	case !metav1.IsControlledBy(secret, claim):
		return nil, nil
	}
	return secret, nil
}

// fail makes a claim Failed, for good, with an event: its status names
// the cluster pod it lost, and its Bound and Ready conditions say why. A
// claim Failed already, or going, is left as it is.
func (r *ClusterClaimReconciler) fail(ctx context.Context, claim *clusterpoolv1alpha1.ClusterClaim, failure *claimFailure) error {
	if failure.settled {
		return nil
	}
	original := claim.DeepCopy()

	status := &claim.Status
	status.Phase = clusterpoolv1alpha1.ClusterClaimFailed
	status.ClusterPod, status.SecretName = failure.clusterPod, failure.secretName
	status.ObservedGeneration = claim.Generation
	for _, conditionType := range []string{clusterpoolv1alpha1.ClusterClaimConditionBound, clusterpoolv1alpha1.ClusterClaimConditionReady} {
		meta.SetStatusCondition(&status.Conditions, metav1.Condition{
			Type:               conditionType,
			Status:             metav1.ConditionFalse,
			Reason:             failure.reason,
			Message:            failure.message,
			ObservedGeneration: claim.Generation,
		})
	}
	if err := r.Status().Patch(ctx, claim, client.MergeFrom(original)); err != nil {
		return fmt.Errorf("update the status: %w", err)
	}

	r.Recorder.Eventf(claim, clusterPodReference(failure.clusterPod, r.pods.namespace), corev1.EventTypeWarning,
		failure.reason, actionFail, "%s", failure.message)
	return nil
}

// recordLostClusterPod records an event on a claim whose status named a
// cluster pod it is no longer bound to: the pod failed, or was deleted,
// before the claim was ready, so the claim binds another.
func (r *ClusterClaimReconciler) recordLostClusterPod(original, claim *clusterpoolv1alpha1.ClusterClaim) {
	lost := original.Status.ClusterPod
	if lost == "" || lost == claim.Status.ClusterPod {
		return
	}
	r.Recorder.Eventf(claim, clusterPodReference(lost, r.pods.namespace), corev1.EventTypeWarning,
		clusterpoolv1alpha1.ClusterClaimReasonClusterPodFailed, actionBind,
		"Cluster pod %s failed before it was ready, so the claim binds another.", lost)
}

// clusterPodReference stands for a cluster pod that may be gone, as an
// event's related object.
func clusterPodReference(name, namespace string) *corev1.Pod {
	return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
}
