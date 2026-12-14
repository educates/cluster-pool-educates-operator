package e2e

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	eventsv1 "k8s.io/api/events/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

// sweepWait bounds how long a swept cluster pod takes to go: the chart's
// sweep interval, a minute, and the pod's termination.
const sweepWait = 2 * time.Minute

var _ = Describe("The sweep", func() {
	It("deletes the cluster pod of a claim deleted with its finalizer stripped", func() {
		s := newSession()
		DeferCleanup(s.end)
		claim := waitForReadyClaim(s.claim())
		pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: clusterPodNamespace, Name: claim.Status.ClusterPod}}

		By("stripping the claim's finalizer and deleting it, so its release never runs")
		deleteWithoutRelease(claim)
		deleted := time.Now()
		Expect(gone(pod)()).To(BeFalse(), "the cluster pod outlives its claim until the sweep")

		By("deleting its cluster pod at the next sweep")
		Eventually(gone(pod)).WithTimeout(sweepWait).WithPolling(e2eInterval).Should(BeTrue(),
			"the sweep deletes the cluster pod %s", pod.Name)
		GinkgoWriter.Printf("The sweep deleted the cluster pod %s %s after its claim went.\n",
			pod.Name, time.Since(deleted).Round(time.Second))

		By("recording ClusterPodSwept on the pool, naming the cluster pod")
		Eventually(poolEvents).WithTimeout(e2eTimeout).WithPolling(e2eInterval).Should(ContainElement(And(
			HaveField("Reason", "ClusterPodSwept"),
			HaveField("Related.Name", pod.Name),
		)))

		By("returning the pool to its warm count")
		waitForWarmCount()
	})
})

// deleteWithoutRelease deletes a claim with its finalizers stripped, as an
// administrator's `kubectl patch` and `kubectl delete` do, so the claim goes
// at once and the operator never releases it. The operator puts its
// finalizer back on a claim it reconciles, so the claim is deleted only as
// it was once stripped, by its resource version, and stripped again if the
// operator came first.
func deleteWithoutRelease(claim *clusterpoolv1alpha1.ClusterClaim) {
	GinkgoHelper()

	Eventually(func(g Gomega) {
		live := &clusterpoolv1alpha1.ClusterClaim{}
		g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(claim), live)).To(Succeed())
		live.Finalizers = nil
		g.Expect(k8sClient.Update(ctx, live)).To(Succeed())
		g.Expect(k8sClient.Delete(ctx, live, client.Preconditions{ResourceVersion: &live.ResourceVersion})).To(Succeed())
	}, e2eTimeout, e2eInterval).Should(Succeed())
	Expect(gone(claim)()).To(BeTrue(), "a claim without a finalizer goes at once")
}

// poolEvents returns the events on the suite's pool.
func poolEvents() []eventsv1.Event {
	GinkgoHelper()

	events := &eventsv1.EventList{}
	Expect(k8sClient.List(ctx, events)).To(Succeed())
	var onPool []eventsv1.Event
	for _, event := range events.Items {
		if event.Regarding.Kind == "ClusterPool" && event.Regarding.Name == poolName {
			onPool = append(onPool, event)
		}
	}
	return onPool
}
