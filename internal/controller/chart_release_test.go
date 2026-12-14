package controller

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
)

var _ = Describe("The chart's operator", func() {
	It("waits two minutes at most for a claim's release, and sweeps each minute, unless the values say otherwise", func() {
		Expect(operatorDurations()).To(SatisfyAll(
			HaveKeyWithValue("--release-timeout", 2*time.Minute),
			HaveKeyWithValue("--sweep-interval", time.Minute),
		))
		Expect(operatorDurations("clusterClaims.releaseTimeout=30s", "clusterPods.sweepInterval=10s")).To(SatisfyAll(
			HaveKeyWithValue("--release-timeout", 30*time.Second),
			HaveKeyWithValue("--sweep-interval", 10*time.Second),
		))
	})

	It("runs the published image of the chart's appVersion unless the values name another", func() {
		Expect(operatorContainer()).To(SatisfyAll(
			HaveField("Image", "ghcr.io/jorgemoralespou/cluster-pool-educates-operator:"+chartAppVersion()),
			HaveField("ImagePullPolicy", corev1.PullIfNotPresent),
		))
		Expect(operatorContainer("image.repository=localhost:5001/cluster-pool/operator", "image.tag=dev")).To(
			HaveField("Image", "localhost:5001/cluster-pool/operator:dev"))
	})

	It("pulls a tag that moves, latest or main, every time, and any other once", func() {
		Expect(operatorContainer("image.tag=latest").ImagePullPolicy).To(Equal(corev1.PullAlways))
		Expect(operatorContainer("image.tag=main").ImagePullPolicy).To(Equal(corev1.PullAlways))
		Expect(operatorContainer("image.tag=v1.2.3").ImagePullPolicy).To(Equal(corev1.PullIfNotPresent))
		Expect(operatorContainer("image.tag=main", "image.pullPolicy=Never").ImagePullPolicy).To(Equal(corev1.PullNever))
	})
})

// operatorContainer renders the chart with the given `--set` values, and
// returns the operator's container.
func operatorContainer(values ...string) corev1.Container {
	GinkgoHelper()

	for _, document := range renderedChart(values...) {
		if document["kind"] != "Deployment" {
			continue
		}
		var deployment appsv1.Deployment
		Expect(runtime.DefaultUnstructuredConverter.FromUnstructured(document, &deployment)).To(Succeed())
		for _, container := range deployment.Spec.Template.Spec.Containers {
			if container.Name == "manager" {
				return container
			}
		}
	}
	Fail("the chart renders no Deployment with the operator's container")
	return corev1.Container{}
}

// chartAppVersion is the appVersion the chart's Chart.yaml declares.
func chartAppVersion() string {
	GinkgoHelper()

	content, err := os.ReadFile(filepath.Join("..", "..", "charts", "cluster-pool-educates-operator", "Chart.yaml"))
	Expect(err).NotTo(HaveOccurred())
	var chart struct {
		AppVersion string `json:"appVersion"`
	}
	Expect(utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(content), 4096).Decode(&chart)).To(Succeed())
	Expect(chart.AppVersion).NotTo(BeEmpty(), "the chart declares an appVersion")
	return chart.AppVersion
}

// operatorDurations renders the chart with the given `--set` values, and
// returns the operator's arguments that give a duration, by flag.
func operatorDurations(values ...string) map[string]time.Duration {
	GinkgoHelper()

	for _, document := range renderedChart(values...) {
		if document["kind"] != "Deployment" {
			continue
		}
		var deployment appsv1.Deployment
		Expect(runtime.DefaultUnstructuredConverter.FromUnstructured(document, &deployment)).To(Succeed())
		durations := map[string]time.Duration{}
		for _, container := range deployment.Spec.Template.Spec.Containers {
			if container.Name != "manager" {
				continue
			}
			for _, arg := range container.Args {
				flag, value, _ := strings.Cut(arg, "=")
				if duration, err := time.ParseDuration(value); err == nil {
					durations[flag] = duration
				}
			}
		}
		return durations
	}
	Fail("the chart renders no Deployment")
	return nil
}
