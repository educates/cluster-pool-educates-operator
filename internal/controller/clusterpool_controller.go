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

	pods, err := r.clusterPods(ctx, pool)
	if err != nil {
		return ctrl.Result{}, err
	}

	for i := range pods {
		if err := r.ensureClusterPodObjects(ctx, &pods[i]); err != nil {
			return ctrl.Result{}, err
		}
	}

	// Enough new pods to keep the warm count unclaimed, as long as claimed
	// and unclaimed together stay within the maximum.
	unclaimed := int32(len(pods)) - countClaimed(pods)
	missing := min(pool.Spec.Warm-unclaimed, pool.Spec.Maximum-int32(len(pods)))
	for range missing {
		pod, err := r.createClusterPod(ctx, pool)
		if err != nil {
			return ctrl.Result{}, err
		}
		log.Info("created a cluster pod", "pod", pod.Name)
		if err := r.ensureClusterPodObjects(ctx, pod); err != nil {
			return ctrl.Result{}, err
		}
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

// ensureClusterPodObjects creates what a cluster pod is missing of its own
// objects: its Secrets, its Service and its NetworkPolicy.
func (r *ClusterPoolReconciler) ensureClusterPodObjects(ctx context.Context, pod *corev1.Pod) error {
	if err := r.ensureClusterPodSecrets(ctx, pod); err != nil {
		return err
	}
	for _, obj := range []client.Object{clusterPodService(pod), clusterPodNetworkPolicy(pod)} {
		if err := r.createIfMissing(ctx, obj); err != nil {
			return err
		}
	}
	return nil
}

// createIfMissing creates an object unless it exists.
func (r *ClusterPoolReconciler) createIfMissing(ctx context.Context, obj client.Object) error {
	existing := obj.DeepCopyObject().(client.Object)
	err := r.Get(ctx, client.ObjectKeyFromObject(obj), existing)
	if !apierrors.IsNotFound(err) {
		return err
	}
	if err := r.Create(ctx, obj); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("create %T %s: %w", obj, obj.GetName(), err)
	}
	return nil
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
