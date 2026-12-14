package controller

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/events"
	"k8s.io/client-go/util/workqueue"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

// The reasons of the events on a pool, one for each moment of a cluster
// pod's life, and the actions they report.
const (
	poolEventReasonClusterPodCreated = "ClusterPodCreated"
	poolEventReasonClusterPodReady   = "ClusterPodReady"
	poolEventReasonClusterPodDeleted = "ClusterPodDeleted"

	actionCreate = "Create"
	actionReady  = "Ready"
	actionDelete = "Delete"
)

// clusterPodEventHandler enqueues a cluster pod's pool whenever the pod
// changes. It also records on the pool that a cluster pod became ready or
// was deleted, which only the change itself shows: a pod deleted is no
// longer there for the reconciler to read. A pod that becomes ready or is
// deleted while the operator is not running has no event.
func clusterPodEventHandler(recorder events.EventRecorder) handler.EventHandler {
	type queue = workqueue.TypedRateLimitingInterface[reconcile.Request]
	return handler.Funcs{
		CreateFunc: func(_ context.Context, e event.CreateEvent, q queue) {
			enqueuePool(e.Object, q)
		},
		UpdateFunc: func(_ context.Context, e event.UpdateEvent, q queue) {
			pool := poolOf(e.ObjectNew)
			if pool == nil {
				return
			}
			oldPod, oldOK := e.ObjectOld.(*corev1.Pod)
			newPod, newOK := e.ObjectNew.(*corev1.Pod)
			if oldOK && newOK && !isReady(oldPod) && isReady(newPod) {
				recorder.Eventf(pool, newPod, corev1.EventTypeNormal, poolEventReasonClusterPodReady, actionReady,
					"Cluster pod %s is ready", newPod.Name)
			}
			enqueuePool(e.ObjectNew, q)
		},
		DeleteFunc: func(_ context.Context, e event.DeleteEvent, q queue) {
			pool := poolOf(e.Object)
			if pool == nil {
				return
			}
			recorder.Eventf(pool, e.Object, corev1.EventTypeNormal, poolEventReasonClusterPodDeleted, actionDelete,
				"Cluster pod %s was deleted", e.Object.GetName())
			enqueuePool(e.Object, q)
		},
		GenericFunc: func(_ context.Context, e event.GenericEvent, q queue) {
			enqueuePool(e.Object, q)
		},
	}
}

// enqueuePool enqueues the pool that controls a cluster pod.
func enqueuePool(obj client.Object, q workqueue.TypedRateLimitingInterface[reconcile.Request]) {
	if pool := poolOf(obj); pool != nil {
		q.Add(reconcile.Request{NamespacedName: client.ObjectKey{Name: pool.Name}})
	}
}

// poolOf returns the pool that controls a cluster pod, as much of it as its
// owner reference names, or nil when no pool controls it.
func poolOf(obj client.Object) *clusterpoolv1alpha1.ClusterPool {
	owner := metav1.GetControllerOf(obj)
	if owner == nil || owner.Kind != "ClusterPool" || owner.APIVersion != clusterpoolv1alpha1.GroupVersion.String() {
		return nil
	}
	return &clusterpoolv1alpha1.ClusterPool{
		ObjectMeta: metav1.ObjectMeta{Name: owner.Name, UID: owner.UID},
	}
}
