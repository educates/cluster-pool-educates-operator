package controller

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

// ClusterPoolReconciler keeps a pool's warm count of unclaimed cluster
// pods, within its maximum.
type ClusterPoolReconciler struct {
	client.Client

	// APIReader reads the pool's cluster pods from the API server rather
	// than the cache, so a pod just created is always counted and the pool
	// never passes its maximum.
	APIReader client.Reader

	// ClusterPodNamespace is the namespace the cluster pods run in.
	ClusterPodNamespace string
}

// +kubebuilder:rbac:groups=clusterpool.operators.educates.dev,resources=clusterpools,verbs=get;list;watch
// +kubebuilder:rbac:groups=clusterpool.operators.educates.dev,resources=clusterpools/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=clusterpool.operators.educates.dev,resources=clusterpools/finalizers,verbs=update

func (r *ClusterPoolReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	pool := &clusterpoolv1alpha1.ClusterPool{}
	if err := r.Get(ctx, req.NamespacedName, pool); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !pool.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}

	pods, err := r.clusterPods(ctx, pool)
	if err != nil {
		return ctrl.Result{}, err
	}

	missing := min(pool.Spec.Warm-int32(len(pods)), pool.Spec.Maximum-int32(len(pods)))
	for range missing {
		pod, err := r.createClusterPod(ctx, pool)
		if err != nil {
			return ctrl.Result{}, err
		}
		log.Info("created a cluster pod", "pod", pod.Name)
	}

	return ctrl.Result{}, nil
}

// clusterPods lists the pool's cluster pods that are not being deleted.
func (r *ClusterPoolReconciler) clusterPods(ctx context.Context, pool *clusterpoolv1alpha1.ClusterPool) ([]corev1.Pod, error) {
	list := &corev1.PodList{}
	if err := r.APIReader.List(ctx, list,
		client.InNamespace(r.ClusterPodNamespace),
		client.MatchingLabels{clusterpoolv1alpha1.LabelPool: pool.Name},
	); err != nil {
		return nil, fmt.Errorf("list the cluster pods: %w", err)
	}
	var pods []corev1.Pod
	for _, pod := range list.Items {
		owner := metav1.GetControllerOf(&pod)
		if owner == nil || owner.UID != pool.UID || !pod.DeletionTimestamp.IsZero() {
			continue
		}
		pods = append(pods, pod)
	}
	return pods, nil
}

// createClusterPod creates a cluster pod of a pool, naming it anew if the
// generated name is taken.
func (r *ClusterPoolReconciler) createClusterPod(ctx context.Context, pool *clusterpoolv1alpha1.ClusterPool) (*corev1.Pod, error) {
	for {
		pod := clusterPod(pool, clusterPodName(pool), r.ClusterPodNamespace)
		err := r.Create(ctx, pod)
		if apierrors.IsAlreadyExists(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("create a cluster pod: %w", err)
		}
		return pod, nil
	}
}

// SetupWithManager registers the reconciler, which watches the pools and
// the cluster pods they own.
func (r *ClusterPoolReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&clusterpoolv1alpha1.ClusterPool{}).
		Owns(&corev1.Pod{}).
		Named("clusterpool").
		Complete(r)
}
