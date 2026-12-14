package controller

import (
	"context"
	"errors"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

// DefaultSweepInterval is how often the sweep runs, unless the operator is
// given another interval.
const DefaultSweepInterval = time.Minute

// poolEventReasonClusterPodSwept is the reason of the event on a pool whose
// cluster pod the sweep deletes, whose action is actionDelete.
const poolEventReasonClusterPodSwept = "ClusterPodSwept"

// clusterPodSweep deletes, at each interval, the claimed cluster pods whose
// claim no longer exists. A claim's release deletes its cluster pod when
// the claim goes; the sweep deletes what a claim that went without its
// release leaves: one whose finalizer was removed by hand while it was
// being deleted, or before the claim reconciler put it back. The manager
// runs it on the leader alone.
type clusterPodSweep struct {
	pods     *clusterPods
	interval time.Duration
}

// Start sweeps at once, and then at each interval until the context ends.
func (s *clusterPodSweep) Start(ctx context.Context) error {
	log := logf.FromContext(ctx).WithName("sweep")
	wait.UntilWithContext(ctx, func(ctx context.Context) {
		if err := s.pods.sweep(ctx); err != nil {
			log.Error(err, "sweep the claimed cluster pods whose claim is gone")
		}
	}, s.interval)
	return nil
}

// sweep deletes each claimed cluster pod whose claim no longer exists, and
// records ClusterPodSwept on its pool. A pod already being deleted is on
// its way, and is left so.
func (c *clusterPods) sweep(ctx context.Context) error {
	list := &corev1.PodList{}
	if err := c.apiReader.List(ctx, list,
		client.InNamespace(c.namespace),
		client.HasLabels{clusterpoolv1alpha1.LabelClaimUID},
	); err != nil {
		return fmt.Errorf("list the claimed cluster pods: %w", err)
	}

	var errs []error
	for i := range list.Items {
		pod := &list.Items[i]
		if !pod.DeletionTimestamp.IsZero() {
			continue
		}
		gone, err := c.claimGone(ctx, pod)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !gone {
			continue
		}
		if err := c.client.Delete(ctx, pod, client.Preconditions{UID: &pod.UID}); client.IgnoreNotFound(err) != nil {
			errs = append(errs, fmt.Errorf("delete the cluster pod %s: %w", pod.Name, err))
			continue
		}
		if pool := poolOf(pod); pool != nil {
			c.recorder.Eventf(pool, pod, corev1.EventTypeWarning, poolEventReasonClusterPodSwept, actionDelete,
				"Deleted cluster pod %s, whose claim %s/%s is gone", pod.Name,
				pod.Labels[clusterpoolv1alpha1.LabelClaimNamespace], pod.Labels[clusterpoolv1alpha1.LabelClaimName])
		}
	}
	return errors.Join(errs...)
}

// claimGone reports whether the claim a cluster pod is bound to no longer
// exists. The claim is the one of the pod's claim UID: a claim of the same
// namespace and name but another UID was made after it went.
func (c *clusterPods) claimGone(ctx context.Context, pod *corev1.Pod) (bool, error) {
	key := types.NamespacedName{
		Namespace: pod.Labels[clusterpoolv1alpha1.LabelClaimNamespace],
		Name:      pod.Labels[clusterpoolv1alpha1.LabelClaimName],
	}
	claim := &clusterpoolv1alpha1.ClusterClaim{}
	err := c.apiReader.Get(ctx, key, claim)
	if apierrors.IsNotFound(err) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the claim %s bound to the cluster pod %s: %w", key, pod.Name, err)
	}
	return string(claim.UID) != pod.Labels[clusterpoolv1alpha1.LabelClaimUID], nil
}
