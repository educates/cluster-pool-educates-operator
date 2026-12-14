package controller

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

var _ = Describe("ClusterPool", func() {
	var stopManager func()

	BeforeEach(func() {
		stopManager = startManager()
	})

	AfterEach(func() {
		stopManager()
		cleanup()
	})

	Describe("its sizes", func() {
		It("rejects a pool whose maximum is below its warm count", func() {
			err := k8sClient.Create(ctx, newPool("too-small", 3, 2))
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "got %v", err)
			Expect(err.Error()).To(ContainSubstring("maximum must not be below warm"))
		})

		It("rejects raising warm above the maximum", func() {
			pool := newPool("raised", 1, 2)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())

			pool.Spec.Warm = 3
			err := k8sClient.Update(ctx, pool)
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "got %v", err)
		})
	})

	Describe("keeping warm cluster pods", func() {
		It("keeps its warm count of cluster pods in the cluster pods' namespace, owned by the pool and shaped by its template", func() {
			pool := newPool("kagent", 2, 3)
			pool.Spec.Template = clusterpoolv1alpha1.ClusterPodTemplate{
				Image:           "registry.example/kagent-cluster-pod:v1",
				ImagePullPolicy: corev1.PullIfNotPresent,
				Env:             []corev1.EnvVar{{Name: "KAGENT_VALUES", Value: "providers: {}"}},
				Args:            []string{"--verbose"},
				Resources: clusterpoolv1alpha1.ClusterPodResources{
					Requests: clusterpoolv1alpha1.ResourceAmounts{CPU: quantity("1"), Memory: quantity("3328Mi")},
					Limits:   clusterpoolv1alpha1.ResourceAmounts{CPU: quantity("4"), Memory: quantity("6Gi")},
				},
				DockerStorage: clusterpoolv1alpha1.DockerStorage{SizeLimit: *quantity("12Gi")},
			}
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())

			pods := eventuallyClusterPods(pool, 2)
			consistentlyClusterPods(pool, 2)

			for _, pod := range pods {
				Expect(pod.Namespace).To(Equal(clusterPodNamespace))
				Expect(pod.Name).To(HavePrefix("kagent-"))

				owner := metav1.GetControllerOf(&pod)
				Expect(owner.APIVersion).To(Equal("clusterpool.operators.educates.dev/v1alpha1"))
				Expect(owner.Kind).To(Equal("ClusterPool"))
				Expect(owner.Name).To(Equal("kagent"))
				Expect(owner.UID).To(Equal(pool.UID))

				Expect(pod.Spec.RestartPolicy).To(Equal(corev1.RestartPolicyNever))
				Expect(pod.Spec.Containers).To(HaveLen(1))
				container := pod.Spec.Containers[0]
				Expect(container.Image).To(Equal("registry.example/kagent-cluster-pod:v1"))
				Expect(container.ImagePullPolicy).To(Equal(corev1.PullIfNotPresent))
				Expect(container.Args).To(Equal([]string{"--verbose"}))
				Expect(container.Env).To(ContainElement(corev1.EnvVar{Name: "KAGENT_VALUES", Value: "providers: {}"}))
				Expect(container.SecurityContext.Privileged).To(HaveValue(BeTrue()))

				Expect(container.Resources.Requests.Cpu().String()).To(Equal("1"))
				Expect(container.Resources.Requests.Memory().String()).To(Equal("3328Mi"))
				Expect(container.Resources.Limits.Cpu().String()).To(Equal("4"))
				Expect(container.Resources.Limits.Memory().String()).To(Equal("6Gi"))

				// Docker's data root, as the image contract has it, is an
				// emptyDir with the pool's size limit.
				Expect(container.VolumeMounts).To(ContainElement(SatisfyAll(
					HaveField("MountPath", "/var/lib/docker"),
					HaveField("Name", Not(BeEmpty())),
				)))
				dockerData := volumeMountedAt(&pod, "/var/lib/docker")
				Expect(dockerData.EmptyDir).NotTo(BeNil())
				Expect(dockerData.EmptyDir.SizeLimit.String()).To(Equal("12Gi"))
			}
		})
	})
})

// volumeMountedAt returns the volume of a cluster pod's container mounted at
// a path.
func volumeMountedAt(pod *corev1.Pod, path string) corev1.Volume {
	GinkgoHelper()

	for _, mount := range pod.Spec.Containers[0].VolumeMounts {
		if mount.MountPath != path {
			continue
		}
		for _, volume := range pod.Spec.Volumes {
			if volume.Name == mount.Name {
				return volume
			}
		}
	}
	Fail("no volume is mounted at " + path)
	return corev1.Volume{}
}
