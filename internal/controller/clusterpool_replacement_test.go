package controller

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	eventsv1 "k8s.io/api/events/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

var _ = Describe("Replacing a pool's cluster pods", func() {
	var stopManager func()

	BeforeEach(func() {
		stopManager = startManager()
	})

	AfterEach(func() {
		stopManager()
		cleanup()
	})

	Describe("the startup timeout", func() {
		It("is 10 minutes for a pool that sets none", func() {
			pool := newPool("default-timeout", 0, 1)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())

			Expect(getPool(pool.Name).Spec.StartupTimeout).To(HaveValue(
				Equal(metav1.Duration{Duration: 10 * time.Minute})))
		})

		It("must be positive", func() {
			for _, timeout := range []time.Duration{0, -time.Minute} {
				pool := newPool("no-timeout", 0, 1)
				pool.Spec.StartupTimeout = &metav1.Duration{Duration: timeout}
				err := k8sClient.Create(ctx, pool)
				Expect(apierrors.IsInvalid(err)).To(BeTrue(), "%s: got %v", timeout, err)
			}
		})

		It("deletes and replaces a cluster pod not ready within it, with a failed event", func() {
			pool := newPool("timed-out", 1, 1)
			pool.Spec.StartupTimeout = &metav1.Duration{Duration: 2 * time.Second}
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			late := eventuallyClusterPods(pool, 1)[0]

			Eventually(func() []string {
				return podNames(clusterPodsOf(pool))
			}, pollTimeout, pollInterval).Should(SatisfyAll(
				HaveLen(1),
				Not(ContainElement(late.Name)),
			))
			Eventually(func() []poolEvent {
				return poolEvents(pool)
			}, pollTimeout, pollInterval).Should(ContainElement(
				poolEvent{Type: corev1.EventTypeWarning, Reason: "ClusterPodFailed", ClusterPod: late.Name}))
			Expect(poolEventNotes(pool, "ClusterPodFailed", late.Name)).To(ContainElement(
				ContainSubstring("not ready within the startup timeout of 2s")))
		})

		It("keeps a cluster pod that was ready within it and later fails its readiness probe", func() {
			pool := newPool("flapping", 1, 1)
			pool.Spec.StartupTimeout = &metav1.Duration{Duration: 2 * time.Second}
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			pod := eventuallyClusterPods(pool, 1)[0]

			markReady(&pod)
			Eventually(func(g Gomega) {
				g.Expect(poolCounts(g, pool.Name)).To(Equal(counts{Warm: 1}))
			}, pollTimeout, pollInterval).Should(Succeed())

			// A busy cluster pod can miss its readiness probe for a while.
			markNotReady(&pod)
			Eventually(func(g Gomega) {
				g.Expect(poolCounts(g, pool.Name)).To(Equal(counts{Starting: 1}))
			}, pollTimeout, pollInterval).Should(Succeed())

			Consistently(func() []string {
				return podNames(clusterPodsOf(pool))
			}, 4*time.Second, pollInterval).Should(Equal([]string{pod.Name}))
			Expect(poolEvents(pool)).NotTo(ContainElement(HaveField("Reason", "ClusterPodFailed")))
		})
	})

	Describe("a cluster pod that exits", func() {
		It("is deleted and replaced, with a failed event naming its exit code and termination message", func() {
			pool := newPool("exited", 1, 1)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			exited := eventuallyClusterPods(pool, 1)[0]

			markExited(&exited, 1, "install: 10-kagent.sh failed")

			Eventually(func() []string {
				return podNames(clusterPodsOf(pool))
			}, pollTimeout, pollInterval).Should(SatisfyAll(
				HaveLen(1),
				Not(ContainElement(exited.Name)),
			))
			Eventually(func() []poolEvent {
				return poolEvents(pool)
			}, pollTimeout, pollInterval).Should(ContainElement(
				poolEvent{Type: corev1.EventTypeWarning, Reason: "ClusterPodFailed", ClusterPod: exited.Name}))
			Expect(poolEventNotes(pool, "ClusterPodFailed", exited.Name)).To(ContainElement(SatisfyAll(
				ContainSubstring("exited with code 1"),
				ContainSubstring("install: 10-kagent.sh failed"),
			)))
		})
	})

	Describe("a change to the pool's template", func() {
		It("replaces the unclaimed cluster pods and leaves the claimed ones running", func() {
			pool := newPool("rolled", 2, 3)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			eventuallyClusterPods(pool, 2)

			claim := newClaim("lab-kagent-w01-rolled", pool.Name)
			Expect(k8sClient.Create(ctx, claim)).To(Succeed())
			claimed := eventuallyBoundClusterPod(claim)
			old := unclaimedOf(eventuallyClusterPods(pool, 3))
			Expect(old).To(HaveLen(2))

			pool = getPool(pool.Name)
			pool.Spec.Template.Image = "registry.example/cluster-pod:v2"
			pool.Spec.Template.DockerStorage.SizeLimit = *quantity("16Gi")
			Expect(k8sClient.Update(ctx, pool)).To(Succeed())

			var replacements []*corev1.Pod
			Eventually(func(g Gomega) {
				pods := clusterPodsOf(pool)
				g.Expect(pods).To(HaveLen(3))
				replacements = unclaimedOf(pods)
				g.Expect(replacements).To(HaveLen(2))
				for _, pod := range replacements {
					g.Expect(pod.Name).NotTo(BeElementOf(old[0].Name, old[1].Name))
				}
			}, pollTimeout, pollInterval).Should(Succeed())
			for _, pod := range replacements {
				Expect(pod.Spec.Containers[0].Image).To(Equal("registry.example/cluster-pod:v2"))
				Expect(volumeMountedAt(pod, "/var/lib/docker").EmptyDir.SizeLimit.String()).To(Equal("16Gi"))
			}

			// The claimed pod runs on, as it was, bound to its claim.
			Consistently(func(g Gomega) {
				g.Expect(boundClusterPods(claim)).To(ConsistOf(SatisfyAll(
					HaveField("Name", claimed.Name),
					HaveField("UID", claimed.UID),
					HaveField("Spec.Containers", ContainElement(HaveField("Image", "registry.example/cluster-pod:v1"))),
				)))
			}, 2*time.Second, pollInterval).Should(Succeed())
			consistentlyClusterPods(pool, 3)

			// The pool records which template made each pod.
			hash := "clusterpool.operators.educates.dev/template-hash"
			Expect(replacements[0].Labels).To(HaveKey(hash))
			Expect(replacements[1].Labels[hash]).To(Equal(replacements[0].Labels[hash]))
			Expect(claimed.Labels[hash]).NotTo(BeEmpty())
			Expect(claimed.Labels[hash]).NotTo(Equal(replacements[0].Labels[hash]))
		})

		It("is the only change that replaces cluster pods", func() {
			pool := newPool("unrolled", 1, 2)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			pod := eventuallyClusterPods(pool, 1)[0]

			pool = getPool(pool.Name)
			pool.Spec.Maximum = 3
			pool.Spec.StartupTimeout = &metav1.Duration{Duration: 20 * time.Minute}
			Expect(k8sClient.Update(ctx, pool)).To(Succeed())

			Consistently(func() []string {
				return podNames(clusterPodsOf(pool))
			}, 2*time.Second, pollInterval).Should(Equal([]string{pod.Name}))
		})
	})

	Describe("lowering warm", func() {
		It("deletes the excess unclaimed cluster pods, starting ones before ready ones, and no claimed one", func() {
			pool := newPool("lowered", 3, 4)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			pods := eventuallyClusterPods(pool, 3)
			markReady(&pods[0])

			// The claim takes the ready pod, and the pool starts a fourth to
			// keep three unclaimed.
			claim := newClaim("lab-kagent-w01-lowered", pool.Name)
			Expect(k8sClient.Create(ctx, claim)).To(Succeed())
			claimed := eventuallyBoundClusterPod(claim)
			Expect(claimed.Name).To(Equal(pods[0].Name))
			eventuallyClusterPods(pool, 4)
			markReady(&pods[1])
			Eventually(func(g Gomega) {
				g.Expect(poolCounts(g, pool.Name)).To(Equal(counts{Warm: 1, Starting: 2, Claimed: 1}))
			}, pollTimeout, pollInterval).Should(Succeed())

			pool = getPool(pool.Name)
			pool.Spec.Warm = 1
			Expect(k8sClient.Update(ctx, pool)).To(Succeed())

			Eventually(func() []string {
				return podNames(clusterPodsOf(pool))
			}, pollTimeout, pollInterval).Should(ConsistOf(claimed.Name, pods[1].Name))
			consistentlyClusterPods(pool, 2)
			Expect(boundClusterPods(claim)).To(ConsistOf(HaveField("Name", claimed.Name)))
		})

		It("deletes the newest starting cluster pods first", func() {
			pool := newPool("lowered-starting", 1, 3)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			oldest := eventuallyClusterPods(pool, 1)[0]

			// Creation times have a resolution of a second.
			time.Sleep(time.Until(oldest.CreationTimestamp.Add(1100 * time.Millisecond)))
			pool = getPool(pool.Name)
			pool.Spec.Warm = 3
			Expect(k8sClient.Update(ctx, pool)).To(Succeed())
			eventuallyClusterPods(pool, 3)

			pool = getPool(pool.Name)
			pool.Spec.Warm = 1
			Expect(k8sClient.Update(ctx, pool)).To(Succeed())

			Eventually(func() []string {
				return podNames(clusterPodsOf(pool))
			}, pollTimeout, pollInterval).Should(Equal([]string{oldest.Name}))
			consistentlyClusterPods(pool, 1)
		})
	})
})

// markExited stands in for the kubelet when a cluster pod's container
// ends: with restartPolicy Never, the pod ends with it, Failed on an error.
func markExited(pod *corev1.Pod, exitCode int32, message string) {
	GinkgoHelper()

	Expect(retry.RetryOnConflict(retry.DefaultRetry, func() error {
		live := &corev1.Pod{}
		if err := k8sClient.Get(ctx, clientKey(pod), live); err != nil {
			return err
		}
		live.Status.Phase = corev1.PodFailed
		if exitCode == 0 {
			live.Status.Phase = corev1.PodSucceeded
		}
		live.Status.Conditions = []corev1.PodCondition{{
			Type:               corev1.PodReady,
			Status:             corev1.ConditionFalse,
			LastTransitionTime: metav1.Now(),
		}}
		live.Status.ContainerStatuses = []corev1.ContainerStatus{{
			Name:    live.Spec.Containers[0].Name,
			Image:   live.Spec.Containers[0].Image,
			ImageID: live.Spec.Containers[0].Image,
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
				ExitCode:   exitCode,
				Reason:     "Error",
				Message:    message,
				StartedAt:  live.CreationTimestamp,
				FinishedAt: metav1.Now(),
			}},
		}}
		return k8sClient.Status().Update(ctx, live)
	})).To(Succeed())
}

// markNotReady stands in for the kubelet when a cluster pod's readiness
// probe fails.
func markNotReady(pod *corev1.Pod) {
	GinkgoHelper()

	Expect(retry.RetryOnConflict(retry.DefaultRetry, func() error {
		live := &corev1.Pod{}
		if err := k8sClient.Get(ctx, clientKey(pod), live); err != nil {
			return err
		}
		live.Status.Conditions = []corev1.PodCondition{{
			Type:               corev1.PodReady,
			Status:             corev1.ConditionFalse,
			LastTransitionTime: metav1.Now(),
		}}
		return k8sClient.Status().Update(ctx, live)
	})).To(Succeed())
}

// poolEventNotes returns the notes of the events of a reason on a pool
// about one of its cluster pods.
func poolEventNotes(pool *clusterpoolv1alpha1.ClusterPool, reason, clusterPod string) []string {
	GinkgoHelper()

	list := &eventsv1.EventList{}
	Expect(k8sClient.List(ctx, list)).To(Succeed())
	var notes []string
	for _, event := range list.Items {
		if event.Regarding.UID == pool.UID && event.Reason == reason &&
			event.Related != nil && event.Related.Name == clusterPod {
			notes = append(notes, event.Note)
		}
	}
	return notes
}
