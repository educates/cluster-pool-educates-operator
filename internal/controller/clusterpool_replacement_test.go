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
