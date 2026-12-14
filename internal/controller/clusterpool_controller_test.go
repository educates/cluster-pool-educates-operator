package controller

import (
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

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

		It("rejects a name that cannot prefix its cluster pods' Service names", func() {
			// A Service's name is a DNS label of at most 63 characters, and
			// a cluster pod's, which its Service takes, adds six to the
			// pool's.
			for _, name := range []string{"kagent.v2", "1kagent", strings.Repeat("k", 58)} {
				err := k8sClient.Create(ctx, newPool(name, 1, 1))
				Expect(apierrors.IsInvalid(err)).To(BeTrue(), "%s: got %v", name, err)
			}
			Expect(k8sClient.Create(ctx, newPool(strings.Repeat("k", 57), 1, 1))).To(Succeed())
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
				dockerData := volumeMountedAt(&pod, "/var/lib/docker")
				Expect(dockerData.EmptyDir).NotTo(BeNil())
				Expect(dockerData.EmptyDir.SizeLimit.String()).To(Equal("12Gi"))
			}
		})

		It("gives each cluster pod what the cluster pod image contract promises", func() {
			pool := newPool("contract", 1, 1)
			pool.Spec.Template.Env = []corev1.EnvVar{{Name: "CLUSTER_POD_DOCKER_PORT", Value: "1234"}}
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())

			pod := eventuallyClusterPods(pool, 1)[0]
			container := pod.Spec.Containers[0]

			// The contract's variables come after the pool's, so the
			// contract's values are the ones the image sees.
			Expect(effectiveEnv(container.Env)).To(Equal(map[string]string{
				"CLUSTER_POD_SERVICE_DNS_NAME": pod.Name + ".cluster-pool-pods.svc.cluster.local",
				"CLUSTER_POD_CLUSTER_NAME":     "session",
				"CLUSTER_POD_DOCKER_PORT":      "2376",
				"CLUSTER_POD_API_SERVER_PORT":  "6443",
			}))
			Expect(container.Ports).To(ConsistOf(
				SatisfyAll(HaveField("Name", "docker"), HaveField("ContainerPort", int32(2376))),
				SatisfyAll(HaveField("Name", "kube-apiserver"), HaveField("ContainerPort", int32(6443))),
			))

			// The pod's own Secret, read-only, where the image reads it.
			certs := volumeMountedAt(&pod, "/etc/cluster-pod/certs")
			Expect(certs.Secret).NotTo(BeNil())
			Expect(container.VolumeMounts).To(ContainElement(SatisfyAll(
				HaveField("MountPath", "/etc/cluster-pod/certs"),
				HaveField("ReadOnly", BeTrue()),
			)))

			// Ready once the image writes its ready marker.
			Expect(container.ReadinessProbe).NotTo(BeNil())
			Expect(container.ReadinessProbe.Exec).NotTo(BeNil())
			Expect(container.ReadinessProbe.Exec.Command).To(Equal(
				[]string{"test", "-f", "/run/cluster-pod/ready"}))
		})

		It("replaces an unclaimed cluster pod that is deleted", func() {
			pool := newPool("replaced", 2, 2)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			pods := eventuallyClusterPods(pool, 2)

			Expect(k8sClient.Delete(ctx, &pods[0])).To(Succeed())

			Eventually(func() []string {
				return podNames(clusterPodsOf(pool))
			}, pollTimeout, pollInterval).Should(SatisfyAll(
				HaveLen(2),
				ContainElement(pods[1].Name),
				Not(ContainElement(pods[0].Name)),
			))
		})

		It("counts a cluster pod being deleted toward its maximum, and replaces it only once it is gone", func() {
			pool := newPool("terminating", 1, 1)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			terminating := eventuallyClusterPods(pool, 1)[0]

			// Something holds the deleted pod, as the kubelet does while the
			// pod's containers stop, so it stays, being deleted.
			hold(&terminating)
			DeferCleanup(unhold, &terminating)
			Expect(k8sClient.Delete(ctx, &terminating)).To(Succeed())

			Consistently(func() []string {
				return podNames(clusterPodsOf(pool))
			}, 2*time.Second, pollInterval).Should(Equal([]string{terminating.Name}),
				"no pod starts while the one being deleted fills the maximum")
			Eventually(func(g Gomega) {
				ready := poolReady(g, pool.Name)
				g.Expect(ready.Reason).To(Equal("AtMaximum"))
				g.Expect(ready.Message).To(Equal(
					"0 cluster pods are claimed and 1 being deleted, so the maximum of 1 leaves room for 0 of the 1 warm."))
			}, pollTimeout, pollInterval).Should(Succeed())

			unhold(&terminating)
			Eventually(func() []string {
				return podNames(clusterPodsOf(pool))
			}, pollTimeout, pollInterval).Should(SatisfyAll(
				HaveLen(1),
				Not(ContainElement(terminating.Name)),
			))
		})

		It("adds cluster pods when warm is raised", func() {
			pool := newPool("raised-warm", 1, 3)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			eventuallyClusterPods(pool, 1)

			pool = getPool(pool.Name)
			pool.Spec.Warm = 3
			Expect(k8sClient.Update(ctx, pool)).To(Succeed())

			eventuallyClusterPods(pool, 3)
			consistentlyClusterPods(pool, 3)
		})

		It("keeps its warm count of unclaimed cluster pods beside its claimed ones, never passing its maximum", func() {
			pool := newPool("capped", 2, 3)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			pods := eventuallyClusterPods(pool, 2)

			// One claimed: the pool starts a third pod to keep two unclaimed.
			first := newClaim("lab-kagent-w01-capped-1", pool.Name)
			Expect(k8sClient.Create(ctx, first)).To(Succeed())
			Expect(pods).To(ContainElement(HaveField("Name", eventuallyBoundClusterPod(first).Name)))
			eventuallyClusterPods(pool, 3)

			// Two claimed: keeping two unclaimed would take four, past the
			// maximum of three.
			second := newClaim("lab-kagent-w01-capped-2", pool.Name)
			Expect(k8sClient.Create(ctx, second)).To(Succeed())
			eventuallyBoundClusterPod(second)
			consistentlyClusterPods(pool, 3)
			Expect(unclaimedOf(clusterPodsOf(pool))).To(HaveLen(1))
		})
	})
})

// unclaimedOf returns the cluster pods bound to no claim.
func unclaimedOf(pods []corev1.Pod) []*corev1.Pod {
	var unclaimed []*corev1.Pod
	for i := range pods {
		if _, claimed := pods[i].Labels[clusterpoolv1alpha1.LabelClaimUID]; !claimed {
			unclaimed = append(unclaimed, &pods[i])
		}
	}
	return unclaimed
}

// podNames returns the names of pods.
func podNames(pods []corev1.Pod) []string {
	names := make([]string, 0, len(pods))
	for _, pod := range pods {
		names = append(names, pod.Name)
	}
	return names
}

var _ = Describe("A cluster pod's own objects", func() {
	var stopManager func()

	BeforeEach(func() {
		stopManager = startManager()
	})

	AfterEach(func() {
		stopManager()
		cleanup()
	})

	It("are a Service and a NetworkPolicy of its name, the NetworkPolicy admitting nothing, and two Secrets, all owned by the pod", func() {
		pool := newPool("objects", 2, 2)
		Expect(k8sClient.Create(ctx, pool)).To(Succeed())
		pods := eventuallyClusterPods(pool, 2)

		for i, pod := range pods {
			other := pods[1-i]
			name := types.NamespacedName{Namespace: clusterPodNamespace, Name: pod.Name}

			service := &corev1.Service{}
			Eventually(func() error {
				return k8sClient.Get(ctx, name, service)
			}, pollTimeout, pollInterval).Should(Succeed())
			Expect(isControlledBy(service, pod.UID)).To(BeTrue(), "the Service is owned by its pod")
			Expect(selects(service.Spec.Selector, &pod)).To(BeTrue())
			Expect(selects(service.Spec.Selector, &other)).To(BeFalse())
			Expect(service.Spec.Ports).To(ConsistOf(
				SatisfyAll(HaveField("Port", int32(2376)), HaveField("TargetPort", intstr.FromString("docker"))),
				SatisfyAll(HaveField("Port", int32(6443)), HaveField("TargetPort", intstr.FromString("kube-apiserver"))),
			))

			policy := &networkingv1.NetworkPolicy{}
			Eventually(func() error {
				return k8sClient.Get(ctx, name, policy)
			}, pollTimeout, pollInterval).Should(Succeed())
			Expect(isControlledBy(policy, pod.UID)).To(BeTrue(), "the NetworkPolicy is owned by its pod")
			Expect(selects(policy.Spec.PodSelector.MatchLabels, &pod)).To(BeTrue())
			Expect(selects(policy.Spec.PodSelector.MatchLabels, &other)).To(BeFalse())
			Expect(policy.Spec.PodSelector.MatchExpressions).To(BeEmpty())
			// Ingress policed, and no rule: nothing is admitted.
			Expect(policy.Spec.PolicyTypes).To(Equal([]networkingv1.PolicyType{networkingv1.PolicyTypeIngress}))
			Expect(policy.Spec.Ingress).To(BeEmpty())

			// Two Secrets, one of them the Secret the pod mounts.
			var secrets []corev1.Secret
			Eventually(func() []corev1.Secret {
				secrets = secretsOwnedBy(&pod)
				return secrets
			}, pollTimeout, pollInterval).Should(HaveLen(2))
			mounted := volumeMountedAt(&pod, "/etc/cluster-pod/certs").Secret.SecretName
			Expect(secrets).To(ContainElement(HaveField("Name", mounted)))
		}
	})
})

var _ = Describe("A cluster pod's start", func() {
	var stopManager func()

	BeforeEach(func() {
		stopManager = startManager()
	})

	AfterEach(func() {
		stopManager()
		cleanup()
	})

	It("is held from scheduling until its own objects exist, its NetworkPolicy admitting nothing", func() {
		watching, err := client.NewWithWatch(cfg, client.Options{Scheme: k8sClient.Scheme()})
		Expect(err).NotTo(HaveOccurred())
		pods, err := watching.Watch(ctx, &corev1.PodList{}, client.InNamespace(clusterPodNamespace),
			client.MatchingLabels{clusterpoolv1alpha1.LabelPool: "held-from-scheduling"})
		Expect(err).NotTo(HaveOccurred())
		defer pods.Stop()

		pool := newPool("held-from-scheduling", 1, 1)
		Expect(k8sClient.Create(ctx, pool)).To(Succeed())

		// Each version of the pod in turn, as the API server records it,
		// until the scheduler may place it.
		var created, schedulable *corev1.Pod
		deadline := time.After(pollTimeout)
		for schedulable == nil {
			select {
			case event := <-pods.ResultChan():
				pod, ok := event.Object.(*corev1.Pod)
				if !ok {
					continue
				}
				if created == nil {
					created = pod
					Expect(created.Spec.SchedulingGates).NotTo(BeEmpty(), "the pod is created held from scheduling")
				}
				if len(pod.Spec.SchedulingGates) == 0 {
					schedulable = pod
				}
			case <-deadline:
				Fail("the cluster pod is never let be scheduled")
			}
		}

		// By the time it may be scheduled, its own objects exist.
		policy := networkPolicyOf(Default, schedulable)
		Expect(isControlledBy(policy, schedulable.UID)).To(BeTrue(), "the NetworkPolicy is owned by its pod")
		Expect(policy.Spec.PolicyTypes).To(Equal([]networkingv1.PolicyType{networkingv1.PolicyTypeIngress}))
		Expect(policy.Spec.Ingress).To(BeEmpty())
		Expect(k8sClient.Get(ctx, clientKey(schedulable), &corev1.Service{})).To(Succeed())
		Expect(secretsOwnedBy(schedulable)).To(HaveLen(2))
	})
})

// selects reports whether a label selector given as a map selects a pod,
// and selects something.
func selects(selector map[string]string, pod *corev1.Pod) bool {
	return len(selector) > 0 && labels.SelectorFromSet(selector).Matches(labels.Set(pod.Labels))
}

// secretsOwnedBy lists the Secrets in the cluster pods' namespace that a
// cluster pod owns.
func secretsOwnedBy(pod *corev1.Pod) []corev1.Secret {
	GinkgoHelper()

	list := &corev1.SecretList{}
	Expect(k8sClient.List(ctx, list, client.InNamespace(clusterPodNamespace))).To(Succeed())
	var owned []corev1.Secret
	for _, secret := range list.Items {
		if isControlledBy(&secret, pod.UID) {
			owned = append(owned, secret)
		}
	}
	return owned
}

// effectiveEnv returns the environment a container sees, where a later
// variable of a name hides an earlier one.
func effectiveEnv(env []corev1.EnvVar) map[string]string {
	values := map[string]string{}
	for _, variable := range env {
		values[variable.Name] = variable.Value
	}
	return values
}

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
