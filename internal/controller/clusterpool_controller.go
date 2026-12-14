package controller

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

// ClusterPoolReconciler keeps a pool's warm count of unclaimed cluster
// pods, within its maximum.
type ClusterPoolReconciler struct {
	client.Client

	// Recorder records events on the pools.
	Recorder events.EventRecorder

	// pods reads and creates the pool's cluster pods.
	pods *clusterPods
}

// +kubebuilder:rbac:groups=clusterpool.operators.educates.dev,resources=clusterpools,verbs=get;list;watch
// +kubebuilder:rbac:groups=clusterpool.operators.educates.dev,resources=clusterpools/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=clusterpool.operators.educates.dev,resources=clusterpools/finalizers,verbs=update
// +kubebuilder:rbac:groups=events.k8s.io,resources=events,verbs=create;patch

// The cluster pods and what is made for each, in the cluster pods' namespace
// alone. `make manifests` writes these grants into a Role in that namespace,
// which the chart names from its value.
// +kubebuilder:rbac:groups="",namespace=cluster-pool-pods,resources=pods,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",namespace=cluster-pool-pods,resources=pods/finalizers,verbs=update
// +kubebuilder:rbac:groups="",namespace=cluster-pool-pods,resources=services,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",namespace=cluster-pool-pods,resources=secrets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=networking.k8s.io,namespace=cluster-pool-pods,resources=networkpolicies,verbs=get;list;watch;create;update;patch;delete

func (r *ClusterPoolReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	pool := &clusterpoolv1alpha1.ClusterPool{}
	if err := r.Get(ctx, req.NamespacedName, pool); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !pool.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}

	pods, deleting, err := r.pods.ofPool(ctx, pool)
	if err != nil {
		return ctrl.Result{}, err
	}

	for i := range pods {
		if err := r.pods.ensureObjects(ctx, &pods[i]); err != nil {
			return ctrl.Result{}, err
		}
	}

	// The pods the pool no longer keeps go, and starting ones are looked at
	// again once they pass the startup timeout.
	pods, untilTimeout, err := r.retire(ctx, pool, pods)
	if err != nil {
		return ctrl.Result{}, err
	}

	// Enough new pods to keep the warm count unclaimed. Creating one stops
	// at the pool's maximum, claimed, unclaimed and being deleted together.
	unclaimed := int32(len(pods)) - countClaimed(pods)
	for range pool.Spec.Warm - unclaimed {
		pod, err := r.pods.create(ctx, pool, nil)
		if err != nil {
			return ctrl.Result{}, err
		}
		if pod == nil {
			break
		}
		log.Info("created a cluster pod", "pod", pod.Name)
		pods = append(pods, *pod)
	}

	if err := r.updateStatus(ctx, pool, pods, deleting); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: untilTimeout}, nil
}

// updateStatus writes a pool's counts of its cluster pods, and its Ready
// condition, which also counts the pods being deleted.
func (r *ClusterPoolReconciler) updateStatus(ctx context.Context, pool *clusterpoolv1alpha1.ClusterPool,
	pods []corev1.Pod, deleting int32) error {
	original := pool.DeepCopy()

	status := &pool.Status
	status.WarmPods, status.StartingPods, status.ClaimedPods = 0, 0, 0
	for i := range pods {
		switch {
		case isClaimed(&pods[i]):
			status.ClaimedPods++
		case isReady(&pods[i]):
			status.WarmPods++
		default:
			status.StartingPods++
		}
	}
	status.ObservedGeneration = pool.Generation
	meta.SetStatusCondition(&status.Conditions, readyCondition(pool, deleting))

	if equality.Semantic.DeepEqual(original.Status, pool.Status) {
		return nil
	}
	if err := r.Status().Patch(ctx, pool, client.MergeFrom(original)); err != nil {
		return fmt.Errorf("update the status: %w", err)
	}
	return nil
}

// readyCondition returns a pool's Ready condition, from its counts and the
// number of its cluster pods being deleted: True when it has its warm count
// of warm pods, and otherwise saying whether they are starting or its
// maximum leaves no room for them.
func readyCondition(pool *clusterpoolv1alpha1.ClusterPool, deleting int32) metav1.Condition {
	spec, status := pool.Spec, pool.Status
	condition := metav1.Condition{
		Type:               clusterpoolv1alpha1.ClusterPoolConditionReady,
		ObservedGeneration: pool.Generation,
	}
	switch {
	case status.WarmPods >= spec.Warm:
		condition.Status = metav1.ConditionTrue
		condition.Reason = clusterpoolv1alpha1.ClusterPoolReasonWarm
		condition.Message = fmt.Sprintf("All %d warm cluster pods are ready.", spec.Warm)
	case status.WarmPods+status.StartingPods < spec.Warm:
		condition.Status = metav1.ConditionFalse
		condition.Reason = clusterpoolv1alpha1.ClusterPoolReasonAtMaximum
		taken := fmt.Sprintf("%d cluster pods are claimed", status.ClaimedPods)
		if deleting > 0 {
			taken += fmt.Sprintf(" and %d being deleted", deleting)
		}
		condition.Message = fmt.Sprintf("%s, so the maximum of %d leaves room for %d of the %d warm.",
			taken, spec.Maximum, max(spec.Maximum-status.ClaimedPods-deleting, 0), spec.Warm)
	default:
		condition.Status = metav1.ConditionFalse
		condition.Reason = clusterpoolv1alpha1.ClusterPoolReasonStarting
		condition.Message = fmt.Sprintf("%d of %d warm cluster pods are ready, %d starting.",
			status.WarmPods, spec.Warm, status.StartingPods)
	}
	return condition
}

// countClaimed counts the cluster pods bound to a claim.
func countClaimed(pods []corev1.Pod) int32 {
	var claimed int32
	for i := range pods {
		if isClaimed(&pods[i]) {
			claimed++
		}
	}
	return claimed
}

// isClaimed reports whether a cluster pod is bound to a claim.
func isClaimed(pod *corev1.Pod) bool {
	_, claimed := pod.Labels[clusterpoolv1alpha1.LabelClaimUID]
	return claimed
}

// isReady reports whether a cluster pod is ready: its readiness probe finds
// the ready marker.
func isReady(pod *corev1.Pod) bool {
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodReady {
			return condition.Status == corev1.ConditionTrue
		}
	}
	return false
}

// SetupWithManager registers the reconciler, which watches the pools and
// the cluster pods they own.
func (r *ClusterPoolReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&clusterpoolv1alpha1.ClusterPool{}).
		Watches(&corev1.Pod{}, clusterPodEventHandler(r.Recorder)).
		Named("clusterpool").
		Complete(r)
}
