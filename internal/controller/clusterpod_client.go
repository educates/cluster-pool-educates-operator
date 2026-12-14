package controller

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

// clusterPods reads, creates and binds the cluster pods of every pool, for
// the pool and claim reconcilers alike. It reads them from the API server
// rather than the cache, so a pod just created or just bound is always seen
// as it is: the pool never passes its maximum, and a claim never binds
// twice.
type clusterPods struct {
	client    client.Client
	apiReader client.Reader
	namespace string

	// recorder records events on the pools.
	recorder events.EventRecorder

	// creating makes counting a pool's cluster pods and creating one a
	// single step, so that the reconcilers, which create pods side by
	// side, never together pass a pool's maximum. One operator replica is
	// active at a time, so a lock in its process is enough.
	creating sync.Mutex
}

// create creates a cluster pod of a pool, with the given labels beside its
// own, and the objects it needs. It creates nothing and returns nil when the
// pool's cluster pods, those being deleted included, already number its
// maximum.
func (c *clusterPods) create(ctx context.Context, pool *clusterpoolv1alpha1.ClusterPool, labels map[string]string) (*corev1.Pod, error) {
	c.creating.Lock()
	defer c.creating.Unlock()

	pods, deleting, err := c.ofPool(ctx, pool)
	if err != nil {
		return nil, err
	}
	if int32(len(pods))+deleting >= pool.Spec.Maximum {
		return nil, nil
	}

	var pod *corev1.Pod
	for {
		pod = clusterPod(pool, clusterPodName(pool), c.namespace)
		maps.Copy(pod.Labels, labels)
		err := c.client.Create(ctx, pod)
		if apierrors.IsAlreadyExists(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("create a cluster pod: %w", err)
		}
		break
	}
	c.recorder.Eventf(pool, pod, corev1.EventTypeNormal, poolEventReasonClusterPodCreated, actionCreate,
		"Created cluster pod %s", pod.Name)
	return pod, c.ensureObjects(ctx, pod)
}

// ensureObjects creates what a cluster pod is missing of its own objects,
// its NetworkPolicy, its Secrets and its Service, keeps its NetworkPolicy
// in step with its binding, and then lets the pod be scheduled. The pod is
// created held from scheduling, so it never runs before its NetworkPolicy
// polices it, and every object is owned by it from the start.
func (c *clusterPods) ensureObjects(ctx context.Context, pod *corev1.Pod) error {
	if err := c.ensureNetworkPolicy(ctx, pod); err != nil {
		return err
	}
	if err := c.ensureSecrets(ctx, pod); err != nil {
		return err
	}
	if err := c.createIfMissing(ctx, clusterPodService(pod)); err != nil {
		return err
	}
	return c.letSchedule(ctx, pod)
}

// letSchedule removes the scheduling gate that holds a cluster pod until
// its own objects exist, so the scheduler places it.
func (c *clusterPods) letSchedule(ctx context.Context, pod *corev1.Pod) error {
	gates := slices.DeleteFunc(slices.Clone(pod.Spec.SchedulingGates), func(gate corev1.PodSchedulingGate) bool {
		return gate.Name == clusterpoolv1alpha1.SchedulingGateClusterPodObjects
	})
	if len(gates) == len(pod.Spec.SchedulingGates) {
		return nil
	}
	patch := client.MergeFrom(pod.DeepCopy())
	pod.Spec.SchedulingGates = gates
	if err := c.client.Patch(ctx, pod, patch); client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("let the cluster pod %s be scheduled: %w", pod.Name, err)
	}
	return nil
}

// ensureNetworkPolicy creates a cluster pod's NetworkPolicy, or updates it
// to admit what the pod's binding admits.
func (c *clusterPods) ensureNetworkPolicy(ctx context.Context, pod *corev1.Pod) error {
	want := clusterPodNetworkPolicy(pod)
	policy := &networkingv1.NetworkPolicy{}
	err := c.client.Get(ctx, client.ObjectKeyFromObject(want), policy)
	if apierrors.IsNotFound(err) {
		if err := c.client.Create(ctx, want); err != nil && !apierrors.IsAlreadyExists(err) {
			return fmt.Errorf("create the NetworkPolicy %s: %w", want.Name, err)
		}
		return nil
	}
	if err != nil || equality.Semantic.DeepEqual(policy.Spec, want.Spec) {
		return err
	}
	policy.Spec = want.Spec
	if err := c.client.Update(ctx, policy); err != nil {
		return fmt.Errorf("update the NetworkPolicy %s: %w", policy.Name, err)
	}
	return nil
}

// createIfMissing creates an object unless it exists.
func (c *clusterPods) createIfMissing(ctx context.Context, obj client.Object) error {
	existing := obj.DeepCopyObject().(client.Object)
	err := c.client.Get(ctx, client.ObjectKeyFromObject(obj), existing)
	if !apierrors.IsNotFound(err) {
		return err
	}
	if err := c.client.Create(ctx, obj); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("create %T %s: %w", obj, obj.GetName(), err)
	}
	return nil
}

// ofPool lists a pool's cluster pods that are not being deleted, and counts
// those that are. A pod being deleted still runs until its containers stop,
// so it still counts toward the pool's maximum until it is gone.
func (c *clusterPods) ofPool(ctx context.Context, pool *clusterpoolv1alpha1.ClusterPool) ([]corev1.Pod, int32, error) {
	list := &corev1.PodList{}
	if err := c.apiReader.List(ctx, list,
		client.InNamespace(c.namespace),
		client.MatchingLabels{clusterpoolv1alpha1.LabelPool: pool.Name},
	); err != nil {
		return nil, 0, fmt.Errorf("list the cluster pods: %w", err)
	}
	var pods []corev1.Pod
	var deleting int32
	for _, pod := range list.Items {
		owner := metav1.GetControllerOf(&pod)
		switch {
		case owner == nil || owner.UID != pool.UID:
		case !pod.DeletionTimestamp.IsZero():
			deleting++
		default:
			pods = append(pods, pod)
		}
	}
	return pods, deleting, nil
}

// boundTo returns the cluster pod bound to a claim that is not being
// deleted, or nil when none is. The pod's labels are the binding's source
// of truth.
func (c *clusterPods) boundTo(ctx context.Context, claim *clusterpoolv1alpha1.ClusterClaim) (*corev1.Pod, error) {
	pods, err := c.allBoundTo(ctx, claim)
	if err != nil {
		return nil, err
	}
	for i := range pods {
		if pods[i].DeletionTimestamp.IsZero() {
			return &pods[i], nil
		}
	}
	return nil, nil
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

// writeBinding binds an unclaimed cluster pod to a claim by writing the
// claim's namespace, name and UID into the pod's labels. The write carries
// the resource version the pod was read at, so it fails with a conflict when
// the pod changed since, and two claims never bind one pod.
func (c *clusterPods) writeBinding(ctx context.Context, pod *corev1.Pod, claim *clusterpoolv1alpha1.ClusterClaim) error {
	patch := client.MergeFromWithOptions(pod.DeepCopy(), client.MergeFromWithOptimisticLock{})
	maps.Copy(pod.Labels, bindingLabels(claim))
	return c.client.Patch(ctx, pod, patch)
}

// bindingLabels returns the labels that bind a cluster pod to a claim.
func bindingLabels(claim *clusterpoolv1alpha1.ClusterClaim) map[string]string {
	return map[string]string{
		clusterpoolv1alpha1.LabelClaimNamespace: claim.Namespace,
		clusterpoolv1alpha1.LabelClaimName:      claim.Name,
		clusterpoolv1alpha1.LabelClaimUID:       string(claim.UID),
	}
}

// clusterPodBinding is the claim a cluster pod is bound to, as the pod's
// binding labels record it.
type clusterPodBinding struct {
	claimNamespace, claimName, claimUID string
}

// bindingOf reads a cluster pod's binding from its labels, and reports
// whether the pod is claimed: bindingLabels writes the claim's UID with its
// namespace and name, and a pod with it is claimed.
func bindingOf(pod client.Object) (clusterPodBinding, bool) {
	labels := pod.GetLabels()
	uid, claimed := labels[clusterpoolv1alpha1.LabelClaimUID]
	return clusterPodBinding{
		claimNamespace: labels[clusterpoolv1alpha1.LabelClaimNamespace],
		claimName:      labels[clusterpoolv1alpha1.LabelClaimName],
		claimUID:       uid,
	}, claimed
}

// claimKey returns the namespace and name of the claim a cluster pod is
// bound to.
func (b clusterPodBinding) claimKey() types.NamespacedName {
	return types.NamespacedName{Namespace: b.claimNamespace, Name: b.claimName}
}
