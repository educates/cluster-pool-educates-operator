package controller

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

// recordLostClusterPod records an event on a claim whose status named a
// cluster pod it is no longer bound to: the pod failed, or was deleted,
// before the claim was ready, so the claim binds another.
func (r *ClusterClaimReconciler) recordLostClusterPod(original, claim *clusterpoolv1alpha1.ClusterClaim) {
	lost := original.Status.ClusterPod
	if lost == "" || lost == claim.Status.ClusterPod {
		return
	}
	r.Recorder.Eventf(claim, clusterPodReference(lost, r.pods.namespace), corev1.EventTypeWarning,
		clusterpoolv1alpha1.ReasonClusterPodFailed, actionBind,
		"Cluster pod %s failed before it was ready, so the claim binds another.", lost)
}

// clusterPodReference stands for a cluster pod that may be gone, as an
// event's related object.
func clusterPodReference(name, namespace string) *corev1.Pod {
	return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
}
