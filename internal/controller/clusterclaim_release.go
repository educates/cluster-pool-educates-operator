package controller

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

// releaseFinalizer holds a claim being deleted until its release is done:
// the cluster pod bound to it is gone.
const releaseFinalizer = "clusterpool.operators.educates.dev/release"

// The reason of the event on a claim whose cluster pod its release deletes,
// and the action it reports.
const (
	reasonReleased = "Released"
	actionRelease  = "Release"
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
// pod goes at once.
//
// A release is the only way a claim's cluster pod is deleted while the
// claim is being deleted: the claim keeps its deletion timestamp, and so is
// never marked Failed, until its cluster pod is gone.
func (r *ClusterClaimReconciler) release(ctx context.Context, claim *clusterpoolv1alpha1.ClusterClaim) (ctrl.Result, error) {
	if !controllerutil.ContainsFinalizer(claim, releaseFinalizer) {
		return ctrl.Result{}, nil
	}

	pods, err := r.pods.allBoundTo(ctx, claim)
	if err != nil {
		return ctrl.Result{}, err
	}
	for i := range pods {
		if err := r.deleteClusterPod(ctx, claim, &pods[i]); err != nil {
			return ctrl.Result{}, err
		}
	}
	// A cluster pod's deletion enqueues the claim bound to it, which then
	// finds it gone.
	if len(pods) > 0 {
		return ctrl.Result{}, nil
	}

	patch := client.MergeFromWithOptions(claim.DeepCopy(), client.MergeFromWithOptimisticLock{})
	controllerutil.RemoveFinalizer(claim, releaseFinalizer)
	if err := r.Patch(ctx, claim, patch); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(fmt.Errorf("remove the release finalizer: %w", err))
	}
	return ctrl.Result{}, nil
}

// deleteClusterPod deletes a cluster pod bound to a claim being released,
// unless it is being deleted already, and records Released on the claim.
func (r *ClusterClaimReconciler) deleteClusterPod(ctx context.Context, claim *clusterpoolv1alpha1.ClusterClaim, pod *corev1.Pod) error {
	if !pod.DeletionTimestamp.IsZero() {
		return nil
	}
	if err := r.Delete(ctx, pod, client.Preconditions{UID: &pod.UID}); client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("delete the cluster pod %s: %w", pod.Name, err)
	}
	r.Recorder.Eventf(claim, pod, corev1.EventTypeNormal, reasonReleased, actionRelease,
		"Deleted cluster pod %s, and with it everything made for it, as the claim goes.", pod.Name)
	return nil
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
