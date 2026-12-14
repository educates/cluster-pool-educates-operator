package controller

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

var _ = Describe("A claim's release", func() {
	var stopManager func()

	BeforeEach(func() {
		stopManager = startManager()
	})

	AfterEach(func() {
		stopManager()
		cleanup()
	})

	It("deletes the cluster pod of a bound claim being deleted, emits Released, and lets the claim go", func() {
		pool := newPool("released", 1, 2)
		Expect(k8sClient.Create(ctx, pool)).To(Succeed())
		eventuallyClusterPods(pool, 1)

		claim := newClaim("lab-kagent-w01-s101", pool.Name)
		Expect(k8sClient.Create(ctx, claim)).To(Succeed())
		pod := eventuallyBoundClusterPod(claim)
		markReady(pod)
		eventuallyClaimSecret(claim)

		// The session ends, and its claim goes with the session's namespace.
		Expect(k8sClient.Delete(ctx, claim)).To(Succeed())

		eventuallyGone(claim)
		Expect(k8sClient.Get(ctx, clientKey(pod), &corev1.Pod{})).To(Satisfy(apierrors.IsNotFound),
			"the claim's cluster pod is gone before the claim goes")
		Eventually(func() []claimEvent {
			return claimEvents(claim)
		}, pollTimeout, pollInterval).Should(ContainElement(
			claimEvent{Type: corev1.EventTypeNormal, Reason: "Released", ClusterPod: pod.Name}))
	})
})

// eventuallyGone waits until a claim is gone from the API server.
func eventuallyGone(claim *clusterpoolv1alpha1.ClusterClaim) {
	GinkgoHelper()

	Eventually(func() error {
		return k8sClient.Get(ctx, clientKey(claim), &clusterpoolv1alpha1.ClusterClaim{})
	}, pollTimeout, pollInterval).Should(Satisfy(apierrors.IsNotFound))
}
