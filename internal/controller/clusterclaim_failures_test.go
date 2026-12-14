package controller

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

var _ = Describe("A ClusterClaim whose cluster pod fails", func() {
	var stopManager func()

	BeforeEach(func() {
		stopManager = startManager()
	})

	AfterEach(func() {
		stopManager()
		cleanup()
	})

	DescribeTable("before the claim is Ready binds another, and is Ready once that one is",
		func(startupTimeout time.Duration, fail func(*corev1.Pod)) {
			// A pool at its maximum: only the failed pod's going makes room
			// for another.
			pool := newPool("rebound", 0, 1)
			pool.Spec.StartupTimeout = &metav1.Duration{Duration: startupTimeout}
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			claim := newClaim("lab-kagent-w01-rebound", pool.Name)
			Expect(k8sClient.Create(ctx, claim)).To(Succeed())
			failed := eventuallyBoundClusterPod(claim)

			fail(failed)

			var replacement *corev1.Pod
			Eventually(func(g Gomega) {
				pods := boundClusterPods(claim)
				g.Expect(pods).To(HaveLen(1))
				g.Expect(pods[0].Name).NotTo(Equal(failed.Name))
				replacement = &pods[0]
			}, pollTimeout, pollInterval).Should(Succeed())
			Expect(podNames(clusterPodsOf(pool))).To(Equal([]string{replacement.Name}))
			markReady(replacement)

			eventuallyClaimSecret(claim)
			Eventually(func(g Gomega) {
				status := getClaim(g, claim).Status
				g.Expect(status.Phase).To(Equal(clusterpoolv1alpha1.ClusterClaimReady))
				g.Expect(status.ClusterPod).To(Equal(replacement.Name))
			}, pollTimeout, pollInterval).Should(Succeed())
			Eventually(func() []claimEvent {
				return claimEvents(claim)
			}, pollTimeout, pollInterval).Should(ContainElements(
				claimEvent{Type: corev1.EventTypeWarning, Reason: "ClusterPodFailed", ClusterPod: failed.Name},
				claimEvent{Type: corev1.EventTypeNormal, Reason: "Bound", ClusterPod: failed.Name},
				claimEvent{Type: corev1.EventTypeNormal, Reason: "Bound", ClusterPod: replacement.Name},
			))
		},
		Entry("when it exits", 10*time.Minute, func(pod *corev1.Pod) {
			markExited(pod, 1, "kind: create cluster failed")
		}),
		Entry("when it is not ready within the startup timeout", 2*time.Second, func(*corev1.Pod) {}),
	)
})
