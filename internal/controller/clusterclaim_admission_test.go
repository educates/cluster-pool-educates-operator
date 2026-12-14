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

var _ = Describe("Admitting a ClusterClaim", func() {
	var stopManager func()

	BeforeEach(func() {
		stopManager = startManager()
	})

	AfterEach(func() {
		stopManager()
		cleanup()
	})

	DescribeTable("refuses a claim that is not a live session's with NotASession and an event, and binds it nothing",
		func(arrange func() *clusterpoolv1alpha1.ClusterClaim) {
			pool := newPool("sessions-only", 1, 2)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			eventuallyClusterPods(pool, 1)

			claim := arrange()
			Expect(k8sClient.Create(ctx, claim)).To(Succeed())

			eventuallyRefused(claim, "NotASession")
			consistentlyUnbound(claim)
		},
		Entry("in a namespace with no WorkshopEnvironment of its name", func() *clusterpoolv1alpha1.ClusterClaim {
			ensureNamespaceExists("not-a-workshop")
			ensureWorkshopSession("not-a-workshop-s001", "not-a-workshop")
			return claimIn("not-a-workshop", "not-a-workshop-s001", "sessions-only")
		}),
		Entry("in the workshop namespace of a WorkshopEnvironment being deleted", func() *clusterpoolv1alpha1.ClusterClaim {
			ensureLiveSession("lab-kagent-w02", "lab-kagent-w02-s001")
			markBeingDeleted(ensureWorkshopEnvironment("lab-kagent-w02"))
			return claimIn("lab-kagent-w02", "lab-kagent-w02-s001", "sessions-only")
		}),
		Entry("named after no WorkshopSession", func() *clusterpoolv1alpha1.ClusterClaim {
			ensureLiveSession(workshopNamespace, "lab-kagent-w01-s101")
			return claimIn(workshopNamespace, "lab-kagent-w01-s102", "sessions-only")
		}),
		Entry("named after a WorkshopSession of another WorkshopEnvironment", func() *clusterpoolv1alpha1.ClusterClaim {
			ensureLiveSession(workshopNamespace, "lab-kagent-w01-s103")
			ensureLiveSession("lab-kagent-w03", "lab-kagent-w01-s104")
			return claimIn(workshopNamespace, "lab-kagent-w01-s104", "sessions-only")
		}),
		Entry("named after a WorkshopSession being deleted", func() *clusterpoolv1alpha1.ClusterClaim {
			ensureLiveSession(workshopNamespace, "lab-kagent-w01-s105")
			markBeingDeleted(ensureWorkshopSession("lab-kagent-w01-s105", workshopNamespace))
			return claimIn(workshopNamespace, "lab-kagent-w01-s105", "sessions-only")
		}),
	)

	It("admits a claim made before its WorkshopSession once the session exists", func() {
		pool := newPool("session-late", 1, 2)
		Expect(k8sClient.Create(ctx, pool)).To(Succeed())
		ensureLiveSession(workshopNamespace, "lab-kagent-w01-s106")
		claim := claimIn(workshopNamespace, "lab-kagent-w01-s107", pool.Name)
		Expect(k8sClient.Create(ctx, claim)).To(Succeed())
		eventuallyRefused(claim, "NotASession")
		consistentlyUnbound(claim)

		ensureWorkshopSession(claim.Name, workshopNamespace)

		eventuallyAdmittedAndBound(claim)
	})

	It("admits a claim made before its namespace's WorkshopEnvironment once the environment exists", func() {
		pool := newPool("environment-late", 1, 2)
		Expect(k8sClient.Create(ctx, pool)).To(Succeed())
		ensureNamespaceExists("lab-kagent-w05")
		ensureWorkshopSession("lab-kagent-w05-s001", "lab-kagent-w05")
		claim := claimIn("lab-kagent-w05", "lab-kagent-w05-s001", pool.Name)
		Expect(k8sClient.Create(ctx, claim)).To(Succeed())
		eventuallyRefused(claim, "NotASession")
		consistentlyUnbound(claim)

		ensureWorkshopEnvironment("lab-kagent-w05")

		eventuallyAdmittedAndBound(claim)
	})

	It("refuses a claim from a namespace its pool's selector does not match with AwaitingAuthorization, and admits it once the namespace is relabelled", func() {
		pool := newPool("course-only", 1, 2)
		pool.Spec.ClaimAuthorization = &clusterpoolv1alpha1.ClusterPoolClaimAuthorization{
			NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
				"training.educates.dev/portal.name": "kagent-course",
			}},
		}
		Expect(k8sClient.Create(ctx, pool)).To(Succeed())
		eventuallyClusterPods(pool, 1)
		labelNamespace("lab-kagent-w06", map[string]string{"training.educates.dev/portal.name": "another-course"})
		ensureLiveSession("lab-kagent-w06", "lab-kagent-w06-s001")
		claim := claimIn("lab-kagent-w06", "lab-kagent-w06-s001", pool.Name)
		Expect(k8sClient.Create(ctx, claim)).To(Succeed())

		eventuallyRefused(claim, "AwaitingAuthorization")
		consistentlyUnbound(claim)

		labelNamespace("lab-kagent-w06", map[string]string{"training.educates.dev/portal.name": "kagent-course"})

		eventuallyAdmittedAndBound(claim)
		Expect(getClaim(Default, claim).Generation).To(Equal(claim.Generation), "the claim itself is untouched")
	})

	It("refuses a claim that presents another shared secret than its pool's with AwaitingAuthorization, and admits it once the pool's matches", func() {
		pool := newPool("secret-2026", 1, 2)
		pool.Spec.ClaimAuthorization = &clusterpoolv1alpha1.ClusterPoolClaimAuthorization{SharedSecret: "kagent-course-2026"}
		Expect(k8sClient.Create(ctx, pool)).To(Succeed())
		eventuallyClusterPods(pool, 1)
		claim := newClaim("lab-kagent-w01-s108", pool.Name)
		claim.Spec.ClaimAuthorization = &clusterpoolv1alpha1.ClusterClaimAuthorization{SharedSecret: "kagent-course-2025"}
		Expect(k8sClient.Create(ctx, claim)).To(Succeed())

		eventuallyRefused(claim, "AwaitingAuthorization")
		consistentlyUnbound(claim)

		pool = getPool(pool.Name)
		pool.Spec.ClaimAuthorization.SharedSecret = "kagent-course-2025"
		Expect(k8sClient.Update(ctx, pool)).To(Succeed())

		eventuallyAdmittedAndBound(claim)
		Expect(getClaim(Default, claim).Generation).To(Equal(claim.Generation), "the claim itself is untouched")
	})

	It("refuses a claim that presents no shared secret to a pool that asks for one with AwaitingAuthorization", func() {
		pool := newPool("secret-asked", 1, 2)
		pool.Spec.ClaimAuthorization = &clusterpoolv1alpha1.ClusterPoolClaimAuthorization{SharedSecret: "kagent-course-2026"}
		Expect(k8sClient.Create(ctx, pool)).To(Succeed())
		eventuallyClusterPods(pool, 1)
		claim := newClaim("lab-kagent-w01-s109", pool.Name)
		Expect(k8sClient.Create(ctx, claim)).To(Succeed())

		eventuallyRefused(claim, "AwaitingAuthorization")
		consistentlyUnbound(claim)
	})

	It("admits a claim from a namespace its pool's selector matches that presents the pool's shared secret", func() {
		pool := newPool("course-and-secret", 1, 2)
		pool.Spec.ClaimAuthorization = &clusterpoolv1alpha1.ClusterPoolClaimAuthorization{
			NamespaceSelector: &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{
				Key:      "training.educates.dev/workshop.name",
				Operator: metav1.LabelSelectorOpIn,
				Values:   []string{"lab-kagent-a01", "lab-kagent-b02"},
			}}},
			SharedSecret: "kagent-course-2026",
		}
		Expect(k8sClient.Create(ctx, pool)).To(Succeed())
		labelNamespace("lab-kagent-w07", map[string]string{"training.educates.dev/workshop.name": "lab-kagent-b02"})
		ensureLiveSession("lab-kagent-w07", "lab-kagent-w07-s001")
		claim := claimIn("lab-kagent-w07", "lab-kagent-w07-s001", pool.Name)
		claim.Spec.ClaimAuthorization = &clusterpoolv1alpha1.ClusterClaimAuthorization{SharedSecret: "kagent-course-2026"}
		Expect(k8sClient.Create(ctx, claim)).To(Succeed())

		eventuallyAdmittedAndBound(claim)
	})

	It("admits, from a pool with no claim authorization, a live session's claim from any workshop namespace", func() {
		pool := newPool("open", 0, 2)
		Expect(k8sClient.Create(ctx, pool)).To(Succeed())
		labelNamespace("lab-kagent-w08", map[string]string{"training.educates.dev/portal.name": "kagent-course"})
		labelNamespace("lab-other-w01", map[string]string{"training.educates.dev/portal.name": "another-course"})
		ensureLiveSession("lab-kagent-w08", "lab-kagent-w08-s001")
		ensureLiveSession("lab-other-w01", "lab-other-w01-s001")
		claims := []*clusterpoolv1alpha1.ClusterClaim{
			claimIn("lab-kagent-w08", "lab-kagent-w08-s001", pool.Name),
			claimIn("lab-other-w01", "lab-other-w01-s001", pool.Name),
		}
		claims[1].Spec.ClaimAuthorization = &clusterpoolv1alpha1.ClusterClaimAuthorization{SharedSecret: "unasked"}
		for _, claim := range claims {
			Expect(k8sClient.Create(ctx, claim)).To(Succeed())
		}

		for _, claim := range claims {
			eventuallyAdmittedAndBound(claim)
		}
	})

	It("keeps a bound claim bound when a later check would refuse it", func() {
		pool := newPool("checked-once", 1, 2)
		pool.Spec.ClaimAuthorization = &clusterpoolv1alpha1.ClusterPoolClaimAuthorization{
			NamespaceSelector: &metav1.LabelSelector{MatchLabels: map[string]string{
				"training.educates.dev/portal.name": "kagent-course",
			}},
		}
		Expect(k8sClient.Create(ctx, pool)).To(Succeed())
		labelNamespace("lab-kagent-w09", map[string]string{"training.educates.dev/portal.name": "kagent-course"})
		ensureLiveSession("lab-kagent-w09", "lab-kagent-w09-s001")
		claim := claimIn("lab-kagent-w09", "lab-kagent-w09-s001", pool.Name)
		Expect(k8sClient.Create(ctx, claim)).To(Succeed())
		pod := eventuallyAdmittedAndBound(claim)

		labelNamespace("lab-kagent-w09", map[string]string{"training.educates.dev/portal.name": "another-course"})
		markBeingDeleted(ensureWorkshopSession("lab-kagent-w09-s001", "lab-kagent-w09"))

		Consistently(func(g Gomega) {
			g.Expect(boundClusterPods(claim)).To(ConsistOf(HaveField("Name", pod.Name)))
			status := getClaim(g, claim).Status
			g.Expect(status.Phase).To(Equal(clusterpoolv1alpha1.ClusterClaimBound))
			g.Expect(status.ClusterPod).To(Equal(pod.Name))
			g.Expect(meta.IsStatusConditionTrue(status.Conditions, "Authorized")).To(BeTrue())
		}, 2*time.Second, pollInterval).Should(Succeed())
	})
})

// claimIn returns a claim on a pool, in a namespace, whether or not a
// session made it.
func claimIn(namespace, name, pool string) *clusterpoolv1alpha1.ClusterClaim {
	return &clusterpoolv1alpha1.ClusterClaim{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec:       clusterpoolv1alpha1.ClusterClaimSpec{Pool: pool},
	}
}

// eventuallyRefused waits until a claim stays Pending with its Authorized
// condition false for the given reason, and an event says so.
func eventuallyRefused(claim *clusterpoolv1alpha1.ClusterClaim, reason string) {
	GinkgoHelper()

	Eventually(func(g Gomega) {
		status := getClaim(g, claim).Status
		g.Expect(status.Phase).To(Equal(clusterpoolv1alpha1.ClusterClaimPending))
		g.Expect(meta.FindStatusCondition(status.Conditions, "Authorized")).To(SatisfyAll(
			Not(BeNil()),
			HaveField("Status", metav1.ConditionFalse),
			HaveField("Reason", reason),
		))
	}, pollTimeout, pollInterval).Should(Succeed())
	Eventually(func() []claimEvent {
		return claimEvents(claim)
	}, pollTimeout, pollInterval).Should(ContainElement(
		claimEvent{Type: corev1.EventTypeWarning, Reason: reason}))
}

// eventuallyAdmittedAndBound waits until a claim's Authorized condition is
// true and a cluster pod is bound to it, and returns the pod.
func eventuallyAdmittedAndBound(claim *clusterpoolv1alpha1.ClusterClaim) *corev1.Pod {
	GinkgoHelper()

	pod := eventuallyBoundClusterPod(claim)
	Eventually(func(g Gomega) {
		status := getClaim(g, claim).Status
		g.Expect(status.ClusterPod).To(Equal(pod.Name))
		g.Expect(meta.FindStatusCondition(status.Conditions, "Authorized")).To(SatisfyAll(
			Not(BeNil()),
			HaveField("Status", metav1.ConditionTrue),
			HaveField("Reason", "Authorized"),
		))
	}, pollTimeout, pollInterval).Should(Succeed())
	return pod
}

// consistentlyUnbound checks that a claim stays bound to no cluster pod.
func consistentlyUnbound(claim *clusterpoolv1alpha1.ClusterClaim) {
	GinkgoHelper()

	Consistently(func(g Gomega) {
		g.Expect(boundClusterPods(claim)).To(BeEmpty())
		status := getClaim(g, claim).Status
		g.Expect(status.Phase).To(Equal(clusterpoolv1alpha1.ClusterClaimPending))
		g.Expect(status.ClusterPod).To(BeEmpty())
	}, 2*time.Second, pollInterval).Should(Succeed())
}
