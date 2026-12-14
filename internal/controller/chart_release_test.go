package controller

import (
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/runtime"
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
})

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
