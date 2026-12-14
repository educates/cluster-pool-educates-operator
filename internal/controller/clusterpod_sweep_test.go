package controller

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/uuid"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

var _ = Describe("The sweep of cluster pods", func() {
	var stopManager func()

	BeforeEach(func() {
		stopManager = startManager()
	})

	AfterEach(func() {
		stopManager()
		cleanup()
	})

	It("deletes, at its interval, a claimed cluster pod whose claim is gone, with an event on the pool", func() {
		pool := newPool("swept", 2, 3)
		Expect(k8sClient.Create(ctx, pool)).To(Succeed())
		pods := eventuallyClusterPods(pool, 2)

		// The sweep runs, and leaves unclaimed pods alone.
		consistentlyClusterPods(pool, 2)

		// A cluster pod bound to a claim that is gone, as a claim deleted
		// without its release leaves it.
		orphan, unclaimed := &pods[0], &pods[1]
		bindToGoneClaim(orphan, "lab-kagent-w01-s201")

		Eventually(func() error {
			return k8sClient.Get(ctx, clientKey(orphan), &corev1.Pod{})
		}, pollTimeout, pollInterval).Should(Satisfy(apierrors.IsNotFound))
		Eventually(func() []poolEvent {
			return poolEvents(pool)
		}, pollTimeout, pollInterval).Should(ContainElement(
			poolEvent{Type: corev1.EventTypeWarning, Reason: "ClusterPodSwept", ClusterPod: orphan.Name}))
		Expect(k8sClient.Get(ctx, clientKey(unclaimed), &corev1.Pod{})).To(Succeed())
	})

	It("deletes a claimed cluster pod whose claim was recreated under the same name, and leaves the new claim's", func() {
		pool := newPool("recreated", 1, 3)
		Expect(k8sClient.Create(ctx, pool)).To(Succeed())
		claim := newClaim("lab-kagent-w01-s202", pool.Name)
		Expect(k8sClient.Create(ctx, claim)).To(Succeed())
		old := eventuallyBoundClusterPod(claim)

		// While the operator is down, the claim is deleted without its
		// release, and a claim of the same name is made again.
		stopManager()
		forceDelete(claim)
		again := newClaim(claim.Name, pool.Name)
		Expect(k8sClient.Create(ctx, again)).To(Succeed())
		stopManager = startManager()

		fresh := eventuallyBoundClusterPod(again)
		Expect(fresh.Name).NotTo(Equal(old.Name))
		Eventually(func() error {
			return k8sClient.Get(ctx, clientKey(old), &corev1.Pod{})
		}, pollTimeout, pollInterval).Should(Satisfy(apierrors.IsNotFound))
		Eventually(func() []poolEvent {
			return poolEvents(pool)
		}, pollTimeout, pollInterval).Should(ContainElement(
			poolEvent{Type: corev1.EventTypeWarning, Reason: "ClusterPodSwept", ClusterPod: old.Name}))
		Consistently(func() []corev1.Pod {
			return boundClusterPods(again)
		}, 2*testSweepInterval, pollInterval).Should(ConsistOf(HaveField("Name", fresh.Name)))
	})
})

// bindToGoneClaim binds a cluster pod, by its labels, to a claim of the
// given name in the workshop namespace that no longer exists.
func bindToGoneClaim(pod *corev1.Pod, name string) {
	GinkgoHelper()

	live := &corev1.Pod{}
	Expect(k8sClient.Get(ctx, clientKey(pod), live)).To(Succeed())
	patch := client.MergeFrom(live.DeepCopy())
	live.Labels[clusterpoolv1alpha1.LabelClaimNamespace] = workshopNamespace
	live.Labels[clusterpoolv1alpha1.LabelClaimName] = name
	live.Labels[clusterpoolv1alpha1.LabelClaimUID] = string(uuid.NewUUID())
	Expect(k8sClient.Patch(ctx, live, patch)).To(Succeed())
}
