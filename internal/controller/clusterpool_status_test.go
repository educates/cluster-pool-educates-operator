package controller

import (
	"encoding/json"
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	eventsv1 "k8s.io/api/events/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

var _ = Describe("A ClusterPool's status and events", func() {
	var stopManager func()

	BeforeEach(func() {
		stopManager = startManager()
	})

	AfterEach(func() {
		stopManager()
		cleanup()
	})

	It("counts a cluster pod as starting until it is ready, then as warm, with an event, and kubectl get shows the counts", func() {
		pool := newPool("counted", 2, 3)
		Expect(k8sClient.Create(ctx, pool)).To(Succeed())
		pods := eventuallyClusterPods(pool, 2)

		Eventually(func(g Gomega) {
			g.Expect(poolCounts(g, pool.Name)).To(Equal(counts{Warm: 0, Starting: 2, Claimed: 0}))
			g.Expect(poolReady(g, pool.Name)).To(HaveField("Status", metav1.ConditionFalse))
		}, pollTimeout, pollInterval).Should(Succeed())

		markReady(&pods[0])

		Eventually(func(g Gomega) {
			g.Expect(poolCounts(g, pool.Name)).To(Equal(counts{Warm: 1, Starting: 1, Claimed: 0}))
		}, pollTimeout, pollInterval).Should(Succeed())
		Eventually(func() []poolEvent {
			return poolEvents(pool)
		}, pollTimeout, pollInterval).Should(ContainElement(
			poolEvent{Type: corev1.EventTypeNormal, Reason: "ClusterPodReady", ClusterPod: pods[0].Name}))
		Expect(poolEvents(pool)).NotTo(ContainElement(
			poolEvent{Type: corev1.EventTypeNormal, Reason: "ClusterPodReady", ClusterPod: pods[1].Name}))

		markReady(&pods[1])

		Eventually(func(g Gomega) {
			g.Expect(poolCounts(g, pool.Name)).To(Equal(counts{Warm: 2, Starting: 0, Claimed: 0}))
			g.Expect(poolReady(g, pool.Name)).To(HaveField("Status", metav1.ConditionTrue))
		}, pollTimeout, pollInterval).Should(Succeed())

		// A claimed pod counts as claimed, and its replacement as starting.
		claim := newClaim("lab-kagent-w01-counted", pool.Name)
		Expect(k8sClient.Create(ctx, claim)).To(Succeed())
		eventuallyBoundClusterPod(claim)

		Eventually(func(g Gomega) {
			g.Expect(poolCounts(g, pool.Name)).To(Equal(counts{Warm: 1, Starting: 1, Claimed: 1}))
		}, pollTimeout, pollInterval).Should(Succeed())
		Eventually(func() map[string]string {
			return printedColumns(pool.Name)
		}, pollTimeout, pollInterval).Should(SatisfyAll(
			HaveKeyWithValue("Warm", "1"),
			HaveKeyWithValue("Starting", "1"),
			HaveKeyWithValue("Claimed", "1"),
			HaveKeyWithValue("Maximum", "3"),
		))

		Expect(getPool(pool.Name).Status.ObservedGeneration).To(Equal(getPool(pool.Name).Generation))
	})

	It("records an event on the pool for each cluster pod created and deleted", func() {
		pool := newPool("eventful", 1, 1)
		Expect(k8sClient.Create(ctx, pool)).To(Succeed())
		first := eventuallyClusterPods(pool, 1)[0]

		Eventually(func() []poolEvent {
			return poolEvents(pool)
		}, pollTimeout, pollInterval).Should(ContainElement(
			poolEvent{Type: corev1.EventTypeNormal, Reason: "ClusterPodCreated", ClusterPod: first.Name}))

		Expect(k8sClient.Delete(ctx, &first)).To(Succeed())

		var replacement corev1.Pod
		Eventually(func(g Gomega) {
			pods := clusterPodsOf(pool)
			g.Expect(pods).To(HaveLen(1))
			g.Expect(pods[0].Name).NotTo(Equal(first.Name))
			replacement = pods[0]
		}, pollTimeout, pollInterval).Should(Succeed())

		Eventually(func() []poolEvent {
			return poolEvents(pool)
		}, pollTimeout, pollInterval).Should(ContainElements(
			poolEvent{Type: corev1.EventTypeNormal, Reason: "ClusterPodDeleted", ClusterPod: first.Name},
			poolEvent{Type: corev1.EventTypeNormal, Reason: "ClusterPodCreated", ClusterPod: replacement.Name},
		))
	})
})

// counts are a pool's counts of its cluster pods.
type counts struct {
	Warm, Starting, Claimed int32
}

// poolCounts reads a pool's counts, from a status computed from its
// current generation.
func poolCounts(g Gomega, name string) counts {
	pool := getPool(name)
	g.Expect(pool.Status.ObservedGeneration).To(Equal(pool.Generation))
	return counts{
		Warm:     pool.Status.WarmPods,
		Starting: pool.Status.StartingPods,
		Claimed:  pool.Status.ClaimedPods,
	}
}

// poolReady reads a pool's Ready condition.
func poolReady(g Gomega, name string) metav1.Condition {
	pool := getPool(name)
	for _, condition := range pool.Status.Conditions {
		if condition.Type == "Ready" {
			return condition
		}
	}
	g.Expect(pool.Status.Conditions).To(ContainElement(HaveField("Type", "Ready")))
	return metav1.Condition{}
}

// markReady stands in for the kubelet, which reports a cluster pod ready
// once its readiness probe finds the ready marker.
func markReady(pod *corev1.Pod) {
	GinkgoHelper()

	live := &corev1.Pod{}
	Expect(k8sClient.Get(ctx, clientKey(pod), live)).To(Succeed())
	live.Status.Phase = corev1.PodRunning
	live.Status.Conditions = []corev1.PodCondition{{
		Type:               corev1.PodReady,
		Status:             corev1.ConditionTrue,
		LastTransitionTime: metav1.Now(),
	}}
	Expect(k8sClient.Status().Update(ctx, live)).To(Succeed())
}

// poolEvent is an event on a pool about one of its cluster pods.
type poolEvent struct {
	Type, Reason, ClusterPod string
}

// poolEvents lists the events on a pool, with the cluster pod each is
// about.
func poolEvents(pool *clusterpoolv1alpha1.ClusterPool) []poolEvent {
	GinkgoHelper()

	list := &eventsv1.EventList{}
	Expect(k8sClient.List(ctx, list)).To(Succeed())
	var events []poolEvent
	for _, event := range list.Items {
		if event.Regarding.UID != pool.UID {
			continue
		}
		var related string
		if event.Related != nil && event.Related.Kind == "Pod" {
			related = event.Related.Name
		}
		events = append(events, poolEvent{Type: event.Type, Reason: event.Reason, ClusterPod: related})
	}
	return events
}

// printedColumns reads a pool as kubectl get prints it.
func printedColumns(name string) map[string]string {
	GinkgoHelper()

	return tableColumns("/apis/clusterpool.operators.educates.dev/v1alpha1/clusterpools/" + name)
}

// tableColumns reads an object as kubectl get prints it: the API server's
// table, from the CRD's printer columns, by column name.
func tableColumns(path string) map[string]string {
	GinkgoHelper()

	clientset, err := kubernetes.NewForConfig(cfg)
	Expect(err).NotTo(HaveOccurred())
	raw, err := clientset.Discovery().RESTClient().Get().
		AbsPath(path).
		SetHeader("Accept", "application/json;as=Table;v=v1;g=meta.k8s.io").
		DoRaw(ctx)
	Expect(err).NotTo(HaveOccurred())

	table := &metav1.Table{}
	Expect(json.Unmarshal(raw, table)).To(Succeed())
	Expect(table.Rows).To(HaveLen(1))
	columns := map[string]string{}
	for i, column := range table.ColumnDefinitions {
		columns[column.Name] = fmt.Sprint(table.Rows[0].Cells[i])
	}
	return columns
}
