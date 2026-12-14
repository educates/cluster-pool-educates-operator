package controller

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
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

	It("after the claim is Ready leaves the claim Failed, with an event, and the claim binds no other, even after a restart", func() {
		pool := newPool("broken", 1, 2)
		Expect(k8sClient.Create(ctx, pool)).To(Succeed())
		claim := newClaim("lab-kagent-w01-broken", pool.Name)
		Expect(k8sClient.Create(ctx, claim)).To(Succeed())
		failed := eventuallyBoundClusterPod(claim)
		markReady(failed)
		eventuallyClaimSecret(claim)
		Eventually(func(g Gomega) {
			g.Expect(getClaim(g, claim).Status.Phase).To(Equal(clusterpoolv1alpha1.ClusterClaimReady))
		}, pollTimeout, pollInterval).Should(Succeed())

		markExited(failed, 137, "")

		eventuallyFailed(claim, "ClusterPodFailed", failed.Name)
		Eventually(func() []claimEvent {
			return claimEvents(claim)
		}, pollTimeout, pollInterval).Should(ContainElement(
			claimEvent{Type: corev1.EventTypeWarning, Reason: "ClusterPodFailed", ClusterPod: failed.Name}))

		// The failed pod went, freeing its place: the pool keeps its warm
		// pod, and the claim takes none of them.
		Eventually(func(g Gomega) {
			pods := clusterPodsOf(pool)
			g.Expect(podNames(pods)).NotTo(ContainElement(failed.Name))
			g.Expect(unclaimedOf(pods)).To(HaveLen(len(pods)))
		}, pollTimeout, pollInterval).Should(Succeed())
		markReady(&clusterPodsOf(pool)[0])
		Consistently(func(g Gomega) {
			g.Expect(boundClusterPods(claim)).To(BeEmpty())
			g.Expect(getClaim(g, claim).Status.Phase).To(Equal(clusterpoolv1alpha1.ClusterClaimFailed))
		}, 2*time.Second, pollInterval).Should(Succeed())

		// The operator restarts, and the claim's status is lost with it.
		stopManager()
		live := getClaim(Default, claim)
		live.Status = clusterpoolv1alpha1.ClusterClaimStatus{}
		Expect(k8sClient.Status().Update(ctx, live)).To(Succeed())
		stopManager = startManager()

		eventuallyFailed(claim, "ClusterPodFailed", failed.Name)
		Consistently(func() []corev1.Pod {
			return boundClusterPods(claim)
		}, 2*time.Second, pollInterval).Should(BeEmpty())
	})
})

var _ = Describe("Deleting a ClusterPool", func() {
	var stopManager func()

	BeforeEach(func() {
		stopManager = startManager()
	})

	AfterEach(func() {
		stopManager()
		cleanup()
	})

	It("deletes its cluster pods, claimed ones included, and leaves their claims Failed", func() {
		pool := newPool("deleted", 1, 3)
		Expect(k8sClient.Create(ctx, pool)).To(Succeed())
		ready := newClaim("lab-kagent-w01-deleted-1", pool.Name)
		Expect(k8sClient.Create(ctx, ready)).To(Succeed())
		readyPod := eventuallyBoundClusterPod(ready)
		markReady(readyPod)
		eventuallyClaimSecret(ready)
		starting := newClaim("lab-kagent-w01-deleted-2", pool.Name)
		Expect(k8sClient.Create(ctx, starting)).To(Succeed())
		startingPod := eventuallyBoundClusterPod(starting)
		Eventually(func(g Gomega) {
			g.Expect(getClaim(g, ready).Status.Phase).To(Equal(clusterpoolv1alpha1.ClusterClaimReady))
			g.Expect(getClaim(g, starting).Status.Phase).To(Equal(clusterpoolv1alpha1.ClusterClaimBound))
		}, pollTimeout, pollInterval).Should(Succeed())
		pods := eventuallyClusterPods(pool, 3)

		// The pool owns every one of its cluster pods, so the garbage
		// collector deletes them with it. envtest runs none, so the test
		// deletes them as it would.
		Expect(k8sClient.Delete(ctx, pool)).To(Succeed())
		for i := range pods {
			Expect(isControlledBy(&pods[i], pool.UID)).To(BeTrue(), pods[i].Name)
			Expect(k8sClient.Delete(ctx, &pods[i])).To(Succeed())
		}

		eventuallyFailed(ready, "PoolDeleted", readyPod.Name)
		eventuallyFailed(starting, "PoolDeleted", startingPod.Name)
		for _, claim := range []*clusterpoolv1alpha1.ClusterClaim{ready, starting} {
			Eventually(func() []claimEvent {
				return claimEvents(claim)
			}, pollTimeout, pollInterval).Should(ContainElement(
				claimEvent{Type: corev1.EventTypeWarning, Reason: "PoolDeleted", ClusterPod: getClaim(Default, claim).Status.ClusterPod}))
		}

		// A pool of the same name, made again, gives them nothing.
		Expect(k8sClient.Create(ctx, newPool("deleted", 1, 3))).To(Succeed())
		Consistently(func(g Gomega) {
			g.Expect(boundClusterPods(ready)).To(BeEmpty())
			g.Expect(boundClusterPods(starting)).To(BeEmpty())
		}, 2*time.Second, pollInterval).Should(Succeed())
	})
})

// eventuallyFailed waits until a claim is Failed for a reason, naming the
// cluster pod it lost, its Bound and Ready conditions false for that
// reason.
func eventuallyFailed(claim *clusterpoolv1alpha1.ClusterClaim, reason, clusterPod string) {
	GinkgoHelper()

	Eventually(func(g Gomega) {
		status := getClaim(g, claim).Status
		g.Expect(status.Phase).To(Equal(clusterpoolv1alpha1.ClusterClaimFailed))
		g.Expect(status.ClusterPod).To(Equal(clusterPod))
		for _, conditionType := range []string{"Bound", "Ready"} {
			g.Expect(meta.FindStatusCondition(status.Conditions, conditionType)).To(SatisfyAll(
				HaveField("Status", metav1.ConditionFalse),
				HaveField("Reason", reason),
			), conditionType)
		}
	}, pollTimeout, pollInterval).Should(Succeed())
}
