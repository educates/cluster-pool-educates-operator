package controller

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

// releaseFinalizer holds a claim being deleted until its release is done:
// the cluster pod bound to it is gone, or the release timeout has passed.
const releaseFinalizer = "clusterpool.operators.educates.dev/release"

// DefaultReleaseTimeout bounds how long a claim being deleted waits for its
// cluster pod to go, unless the operator is given another bound.
const DefaultReleaseTimeout = 2 * time.Minute

// releaseRetry is how soon a release that failed is tried again. A fixed
// interval, rather than the controller's growing backoff, keeps the retries
// inside the release timeout.
const releaseRetry = 5 * time.Second

// The reasons of the events on a claim about its release, and the action
// they report.
const (
	claimEventReasonReleased        = "Released"
	claimEventReasonReleaseTimedOut = "ReleaseTimedOut"
	actionRelease                   = "Release"
)

// Adding and removing the release finalizer updates the claim itself.
// +kubebuilder:rbac:groups=clusterpool.operators.educates.dev,resources=clusterclaims,verbs=update;patch

// ensureReleaseFinalizer puts the release finalizer on a claim. The claim
// reconciler does so before it ever binds the claim, so no bound claim goes
// without its release.
func (r *ClusterClaimReconciler) ensureReleaseFinalizer(ctx context.Context, claim *clusterpoolv1alpha1.ClusterClaim) error {
	if controllerutil.ContainsFinalizer(claim, releaseFinalizer) {
		return nil
	}
	patch := client.MergeFromWithOptions(claim.DeepCopy(), client.MergeFromWithOptimisticLock{})
	controllerutil.AddFinalizer(claim, releaseFinalizer)
	if err := r.Patch(ctx, claim, patch); err != nil {
		return fmt.Errorf("add the release finalizer: %w", err)
	}
	return nil
}

// release releases a claim being deleted. It deletes the cluster pod bound
// to the claim, which takes its Service, NetworkPolicy and Secrets with it,
// and lets the claim go once the pod is gone. A claim bound to no cluster
// pod goes at once. Once the release timeout has passed since the claim's
// deletion, the claim goes whatever happened, with a warning, so a session's
// namespace never waits longer; the sweep deletes a cluster pod left so.
//
// A release is the only way a claim's cluster pod is deleted while the
// claim is being deleted: the claim keeps its deletion timestamp, and so is
// never marked Failed, until its cluster pod is gone.
func (r *ClusterClaimReconciler) release(ctx context.Context, claim *clusterpoolv1alpha1.ClusterClaim) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(claim, releaseFinalizer) {
		return ctrl.Result{}, nil
	}

	left, err := r.deleteClusterPods(ctx, claim)
	remaining := r.ReleaseTimeout - time.Since(claim.DeletionTimestamp.Time)
	switch {
	case err != nil && remaining > 0:
		logf.FromContext(ctx).Error(err, "release the claim, to be tried again")
		return ctrl.Result{RequeueAfter: min(remaining, releaseRetry)}, nil
	case len(left) > 0 && remaining > 0:
		// A cluster pod's deletion enqueues the claim bound to it, which
		// then finds it gone.
		return ctrl.Result{RequeueAfter: remaining}, nil
	case err != nil:
		r.Recorder.Eventf(claim, nil, corev1.EventTypeWarning, claimEventReasonReleaseTimedOut, actionRelease,
			"The claim's release did not finish within %s: %v. The claim goes without waiting longer.",
			r.ReleaseTimeout, err)
	case len(left) > 0:
		r.Recorder.Eventf(claim, &left[0], corev1.EventTypeWarning, claimEventReasonReleaseTimedOut, actionRelease,
			"Cluster pod %s is not gone %s after the claim was deleted. The claim goes without waiting longer.",
			left[0].Name, r.ReleaseTimeout)
	}

	patch := client.MergeFromWithOptions(claim.DeepCopy(), client.MergeFromWithOptimisticLock{})
	controllerutil.RemoveFinalizer(claim, releaseFinalizer)
	if err := r.Patch(ctx, claim, patch); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(fmt.Errorf("remove the release finalizer: %w", err))
	}
	return ctrl.Result{}, nil
}

// deleteClusterPods deletes the cluster pods bound to a claim being
// released, recording Released on the claim for each, and returns those
// not gone yet.
func (r *ClusterClaimReconciler) deleteClusterPods(ctx context.Context, claim *clusterpoolv1alpha1.ClusterClaim) ([]corev1.Pod, error) {
	pods, err := r.pods.allBoundTo(ctx, claim)
	if err != nil {
		return nil, err
	}
	for i := range pods {
		pod := &pods[i]
		if !pod.DeletionTimestamp.IsZero() {
			continue
		}
		if err := r.Delete(ctx, pod, client.Preconditions{UID: &pod.UID}); client.IgnoreNotFound(err) != nil {
			return pods, fmt.Errorf("delete the cluster pod %s: %w", pod.Name, err)
		}
		r.Recorder.Eventf(claim, pod, corev1.EventTypeNormal, claimEventReasonReleased, actionRelease,
			"Deleted cluster pod %s, and with it everything made for it, as the claim goes.", pod.Name)
	}
	return pods, nil
}

// allBoundTo lists the cluster pods bound to a claim, those being deleted
// included.
func (c *clusterPods) allBoundTo(ctx context.Context, claim *clusterpoolv1alpha1.ClusterClaim) ([]corev1.Pod, error) {
	list := &corev1.PodList{}
	if err := c.apiReader.List(ctx, list,
		client.InNamespace(c.namespace),
		client.MatchingLabels{clusterpoolv1alpha1.LabelClaimUID: string(claim.UID)},
	); err != nil {
		return nil, fmt.Errorf("list the cluster pods bound to the claim: %w", err)
	}
	return list.Items, nil
}
