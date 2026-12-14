package controller

import (
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	eventsv1 "k8s.io/api/events/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

var _ = Describe("ClusterClaim", func() {
	var stopManager func()

	BeforeEach(func() {
		ensureNamespaceExists(workshopNamespace)
		stopManager = startManager()
	})

	AfterEach(func() {
		stopManager()
		cleanup()
	})

	Describe("binding", func() {
		It("binds a ready unclaimed cluster pod before a starting one, recording the binding on the pod", func() {
			pool := newPool("ready-first", 2, 3)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			pods := eventuallyClusterPods(pool, 2)
			markReady(&pods[1])

			claim := newClaim("lab-kagent-w01-s001", pool.Name)
			Expect(k8sClient.Create(ctx, claim)).To(Succeed())

			pod := eventuallyBoundClusterPod(claim)
			Expect(pod.Name).To(Equal(pods[1].Name))
			Expect(pod.Labels).To(SatisfyAll(
				HaveKeyWithValue("clusterpool.operators.educates.dev/claim-namespace", workshopNamespace),
				HaveKeyWithValue("clusterpool.operators.educates.dev/claim-name", "lab-kagent-w01-s001"),
				HaveKeyWithValue("clusterpool.operators.educates.dev/claim-uid", string(claim.UID)),
			))

			Eventually(func(g Gomega) {
				status := getClaim(g, claim).Status
				g.Expect(status.ClusterPod).To(Equal(pods[1].Name))
				g.Expect(meta.IsStatusConditionTrue(status.Conditions, "Bound")).To(BeTrue())
			}, pollTimeout, pollInterval).Should(Succeed())
		})

		It("binds the oldest starting cluster pod when none is ready, rather than a newer one or a new one", func() {
			pool := newPool("oldest-starting", 1, 3)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			oldest := eventuallyClusterPods(pool, 1)[0]

			// Creation times have a resolution of a second.
			time.Sleep(time.Until(oldest.CreationTimestamp.Add(1100 * time.Millisecond)))
			pool = getPool(pool.Name)
			pool.Spec.Warm = 2
			Expect(k8sClient.Update(ctx, pool)).To(Succeed())
			eventuallyClusterPods(pool, 2)

			claim := newClaim("lab-kagent-w01-s002", pool.Name)
			Expect(k8sClient.Create(ctx, claim)).To(Succeed())

			Expect(eventuallyBoundClusterPod(claim).Name).To(Equal(oldest.Name))
		})

		It("binds a new cluster pod of its pool when none is unclaimed and the pool is below its maximum", func() {
			pool := newPool("on-demand", 0, 1)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			consistentlyClusterPods(pool, 0)

			claim := newClaim("lab-kagent-w01-s003", pool.Name)
			Expect(k8sClient.Create(ctx, claim)).To(Succeed())

			pod := eventuallyBoundClusterPod(claim)
			Expect(isControlledBy(pod, pool.UID)).To(BeTrue(), "the new cluster pod is the pool's")
			Expect(pod.Name).To(HavePrefix("on-demand-"))
			consistentlyClusterPods(pool, 1)

			// It has its own objects, as every cluster pod does.
			Eventually(func() []corev1.Secret {
				return secretsOwnedBy(pod)
			}, pollTimeout, pollInterval).Should(HaveLen(2))
			Eventually(func() []poolEvent {
				return poolEvents(pool)
			}, pollTimeout, pollInterval).Should(ContainElement(
				poolEvent{Type: corev1.EventTypeNormal, Reason: "ClusterPodCreated", ClusterPod: pod.Name}))
		})
	})

	Describe("racing", func() {
		It("binds one of two claims racing for the one unclaimed pod of a pool at its maximum, and leaves the other waiting with PoolFull", func() {
			pool := newPool("raced", 1, 1)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			only := eventuallyClusterPods(pool, 1)[0]
			markReady(&only)

			claims := []*clusterpoolv1alpha1.ClusterClaim{
				newClaim("lab-kagent-w01-s007", pool.Name),
				newClaim("lab-kagent-w01-s008", pool.Name),
			}
			var created sync.WaitGroup
			for _, claim := range claims {
				created.Go(func() {
					defer GinkgoRecover()
					Expect(k8sClient.Create(ctx, claim)).To(Succeed())
				})
			}
			created.Wait()

			var winner, loser *clusterpoolv1alpha1.ClusterClaim
			Eventually(func(g Gomega) {
				winner, loser = nil, nil
				for _, claim := range claims {
					switch status := getClaim(g, claim).Status; {
					case status.ClusterPod == only.Name:
						winner = claim
					case meta.FindStatusCondition(status.Conditions, "Bound") != nil &&
						meta.FindStatusCondition(status.Conditions, "Bound").Reason == "PoolFull":
						loser = claim
					}
				}
				g.Expect(winner).NotTo(BeNil(), "a claim is bound to the pool's pod")
				g.Expect(loser).NotTo(BeNil(), "a claim waits with PoolFull")
			}, pollTimeout, pollInterval).Should(Succeed())

			Consistently(func(g Gomega) {
				g.Expect(boundClusterPods(winner)).To(ConsistOf(HaveField("Name", only.Name)))
				g.Expect(boundClusterPods(loser)).To(BeEmpty())
				g.Expect(getClaim(g, loser).Status.Phase).To(Equal(clusterpoolv1alpha1.ClusterClaimPending))
			}, 2*time.Second, pollInterval).Should(Succeed())
			consistentlyClusterPods(pool, 1)
		})
	})

	Describe("waiting", func() {
		It("stays Pending with PoolFull while its pool is at its maximum with no unclaimed pod, and binds once a pod frees", func() {
			pool := newPool("full", 1, 1)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			eventuallyClusterPods(pool, 1)

			first := newClaim("lab-kagent-w01-s004", pool.Name)
			Expect(k8sClient.Create(ctx, first)).To(Succeed())
			taken := eventuallyBoundClusterPod(first)

			waiting := newClaim("lab-kagent-w01-s005", pool.Name)
			Expect(k8sClient.Create(ctx, waiting)).To(Succeed())

			Eventually(func(g Gomega) {
				status := getClaim(g, waiting).Status
				g.Expect(status.Phase).To(Equal(clusterpoolv1alpha1.ClusterClaimPending))
				g.Expect(status.ClusterPod).To(BeEmpty())
				g.Expect(meta.FindStatusCondition(status.Conditions, "Bound")).To(SatisfyAll(
					HaveField("Status", metav1.ConditionFalse),
					HaveField("Reason", "PoolFull"),
				))
			}, pollTimeout, pollInterval).Should(Succeed())
			Eventually(func() []claimEvent {
				return claimEvents(waiting)
			}, pollTimeout, pollInterval).Should(ContainElement(
				claimEvent{Type: corev1.EventTypeWarning, Reason: "PoolFull"}))
			Consistently(func() []corev1.Pod {
				return boundClusterPods(waiting)
			}, 2*time.Second, pollInterval).Should(BeEmpty())
			consistentlyClusterPods(pool, 1)

			// The first claim goes, and its cluster pod with it, as a
			// session's end releases them.
			Expect(k8sClient.Delete(ctx, first)).To(Succeed())
			Expect(k8sClient.Delete(ctx, taken)).To(Succeed())

			pod := eventuallyBoundClusterPod(waiting)
			Expect(pod.Name).NotTo(Equal(taken.Name))
			Eventually(func(g Gomega) {
				status := getClaim(g, waiting).Status
				g.Expect(status.ClusterPod).To(Equal(pod.Name))
				g.Expect(meta.FindStatusCondition(status.Conditions, "Bound")).To(SatisfyAll(
					HaveField("Status", metav1.ConditionTrue),
					HaveField("Reason", "Bound"),
				))
			}, pollTimeout, pollInterval).Should(Succeed())
			Eventually(func() []claimEvent {
				return claimEvents(waiting)
			}, pollTimeout, pollInterval).Should(ContainElement(
				claimEvent{Type: corev1.EventTypeNormal, Reason: "Bound", ClusterPod: pod.Name}))
		})

		It("stays Pending with PoolNotFound while its pool does not exist, and binds once it does", func() {
			claim := newClaim("lab-kagent-w01-s006", "late")
			Expect(k8sClient.Create(ctx, claim)).To(Succeed())

			Eventually(func(g Gomega) {
				status := getClaim(g, claim).Status
				g.Expect(status.Phase).To(Equal(clusterpoolv1alpha1.ClusterClaimPending))
				g.Expect(meta.FindStatusCondition(status.Conditions, "Bound")).To(SatisfyAll(
					HaveField("Status", metav1.ConditionFalse),
					HaveField("Reason", "PoolNotFound"),
				))
			}, pollTimeout, pollInterval).Should(Succeed())
			Eventually(func() []claimEvent {
				return claimEvents(claim)
			}, pollTimeout, pollInterval).Should(ContainElement(
				claimEvent{Type: corev1.EventTypeWarning, Reason: "PoolNotFound"}))

			pool := newPool("late", 0, 1)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())

			pod := eventuallyBoundClusterPod(claim)
			Expect(isControlledBy(pod, pool.UID)).To(BeTrue())
			Eventually(func(g Gomega) {
				g.Expect(getClaim(g, claim).Status.ClusterPod).To(Equal(pod.Name))
			}, pollTimeout, pollInterval).Should(Succeed())
		})
	})
})

// claimEvent is an event on a claim, with the cluster pod it names.
type claimEvent struct {
	Type, Reason, ClusterPod string
}

// claimEvents lists the events on a claim.
func claimEvents(claim *clusterpoolv1alpha1.ClusterClaim) []claimEvent {
	GinkgoHelper()

	list := &eventsv1.EventList{}
	Expect(k8sClient.List(ctx, list, client.InNamespace(claim.Namespace))).To(Succeed())
	var events []claimEvent
	for _, event := range list.Items {
		if event.Regarding.UID != claim.UID {
			continue
		}
		var related string
		if event.Related != nil && event.Related.Kind == "Pod" {
			related = event.Related.Name
		}
		events = append(events, claimEvent{Type: event.Type, Reason: event.Reason, ClusterPod: related})
	}
	return events
}

// workshopNamespace stands in for a workshop namespace, where a session's
// claim is made.
const workshopNamespace = "lab-kagent-w01"

// newClaim returns a claim on a pool, in the workshop namespace.
func newClaim(name, pool string) *clusterpoolv1alpha1.ClusterClaim {
	return &clusterpoolv1alpha1.ClusterClaim{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: workshopNamespace},
		Spec:       clusterpoolv1alpha1.ClusterClaimSpec{Pool: pool},
	}
}

// getClaim re-reads a claim.
func getClaim(g Gomega, claim *clusterpoolv1alpha1.ClusterClaim) *clusterpoolv1alpha1.ClusterClaim {
	live := &clusterpoolv1alpha1.ClusterClaim{}
	g.Expect(k8sClient.Get(ctx, clientKey(claim), live)).To(Succeed())
	return live
}

// boundClusterPods lists the cluster pods whose labels bind them to a claim.
func boundClusterPods(claim *clusterpoolv1alpha1.ClusterClaim) []corev1.Pod {
	GinkgoHelper()

	pods := &corev1.PodList{}
	Expect(k8sClient.List(ctx, pods, client.InNamespace(clusterPodNamespace), client.MatchingLabels{
		clusterpoolv1alpha1.LabelClaimUID: string(claim.UID),
	})).To(Succeed())
	return pods.Items
}

// eventuallyBoundClusterPod waits until one cluster pod is bound to a claim,
// and returns it.
func eventuallyBoundClusterPod(claim *clusterpoolv1alpha1.ClusterClaim) *corev1.Pod {
	GinkgoHelper()

	var pods []corev1.Pod
	Eventually(func() []corev1.Pod {
		pods = boundClusterPods(claim)
		return pods
	}, pollTimeout, pollInterval).Should(HaveLen(1))
	return &pods[0]
}
