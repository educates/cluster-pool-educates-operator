package controller

import (
	"slices"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"sigs.k8s.io/controller-runtime/pkg/client"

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

	It("lets a claim bound to no cluster pod go at once", func() {
		claim := newClaim("lab-kagent-w01-s102", "absent")
		Expect(k8sClient.Create(ctx, claim)).To(Succeed())
		Eventually(func(g Gomega) {
			live := getClaim(g, claim)
			g.Expect(live.Finalizers).NotTo(BeEmpty(), "the operator holds every claim it reconciles")
			g.Expect(meta.FindStatusCondition(live.Status.Conditions, "Bound")).To(
				HaveField("Reason", "PoolNotFound"))
		}, pollTimeout, pollInterval).Should(Succeed())

		Expect(k8sClient.Delete(ctx, claim)).To(Succeed())

		Eventually(func() error {
			return k8sClient.Get(ctx, clientKey(claim), &clusterpoolv1alpha1.ClusterClaim{})
		}, time.Second, pollInterval).Should(Satisfy(apierrors.IsNotFound),
			"the claim goes well before the release timeout")
		Expect(claimEvents(claim)).NotTo(ContainElement(HaveField("Reason", "Released")))
	})

	It("lets a claim go once the release timeout passes, when its cluster pod does not go, with a warning", func() {
		pool := newPool("stuck", 0, 1)
		Expect(k8sClient.Create(ctx, pool)).To(Succeed())
		claim := newClaim("lab-kagent-w01-s103", pool.Name)
		Expect(k8sClient.Create(ctx, claim)).To(Succeed())
		pod := eventuallyBoundClusterPod(claim)

		// Something other than the operator holds the cluster pod, so
		// deleting it leaves it terminating.
		hold(pod)
		DeferCleanup(unhold, pod)

		Expect(k8sClient.Delete(ctx, claim)).To(Succeed())

		// A deletion timestamp has a resolution of a second, so the timeout
		// may pass up to a second before it does by the spec's clock.
		Consistently(func() error {
			return k8sClient.Get(ctx, clientKey(claim), &clusterpoolv1alpha1.ClusterClaim{})
		}, testReleaseTimeout-2*time.Second, pollInterval).Should(Succeed(), "the claim waits for its cluster pod")
		eventuallyGone(claim)

		live := &corev1.Pod{}
		Expect(k8sClient.Get(ctx, clientKey(pod), live)).To(Succeed())
		Expect(live.DeletionTimestamp).NotTo(BeNil(), "the release deleted the cluster pod")
		Eventually(func() []claimEvent {
			return claimEvents(claim)
		}, pollTimeout, pollInterval).Should(ContainElements(
			claimEvent{Type: corev1.EventTypeNormal, Reason: "Released", ClusterPod: pod.Name},
			claimEvent{Type: corev1.EventTypeWarning, Reason: "ReleaseTimedOut", ClusterPod: pod.Name},
		))
	})
})

// holdFinalizer stands in for something other than the operator that keeps
// a cluster pod from going once it is deleted.
const holdFinalizer = "test.clusterpool.operators.educates.dev/hold"

// hold keeps a cluster pod from going once it is deleted.
func hold(pod *corev1.Pod) {
	GinkgoHelper()

	live := &corev1.Pod{}
	Expect(k8sClient.Get(ctx, clientKey(pod), live)).To(Succeed())
	live.Finalizers = append(live.Finalizers, holdFinalizer)
	Expect(k8sClient.Update(ctx, live)).To(Succeed())
}

// unhold lets a held cluster pod go.
func unhold(pod *corev1.Pod) {
	GinkgoHelper()

	Eventually(func() error {
		live := &corev1.Pod{}
		if err := k8sClient.Get(ctx, clientKey(pod), live); err != nil {
			return client.IgnoreNotFound(err)
		}
		live.Finalizers = slices.DeleteFunc(live.Finalizers, func(f string) bool { return f == holdFinalizer })
		return k8sClient.Update(ctx, live)
	}, pollTimeout, pollInterval).Should(Succeed())
}

// eventuallyGone waits until a claim is gone from the API server.
func eventuallyGone(claim *clusterpoolv1alpha1.ClusterClaim) {
	GinkgoHelper()

	Eventually(func() error {
		return k8sClient.Get(ctx, clientKey(claim), &clusterpoolv1alpha1.ClusterClaim{})
	}, pollTimeout, pollInterval).Should(Satisfy(apierrors.IsNotFound))
}
