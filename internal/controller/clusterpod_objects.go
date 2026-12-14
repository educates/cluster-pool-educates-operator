package controller

import (
	"strconv"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	utilrand "k8s.io/apimachinery/pkg/util/rand"
	"k8s.io/utils/ptr"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

const (
	// clusterPodContainer names a cluster pod's one container.
	clusterPodContainer = "cluster"

	// dockerDataVolume names the emptyDir Docker's data root is on.
	dockerDataVolume = "docker-data"
	// certsVolume names the volume of the cluster pod's own Secret.
	certsVolume = "certs"

	// The names of the Docker and API server ports, on the cluster pod and
	// its Service.
	dockerPortName    = "docker"
	apiServerPortName = "kube-apiserver"
)

// serviceDNSName is the DNS name of a cluster pod's Service, which its
// certificates name and its claimant reaches it by.
func serviceDNSName(name, namespace string) string {
	return name + "." + namespace + ".svc.cluster.local"
}

// certsSecretName names the Secret a cluster pod mounts.
func certsSecretName(podName string) string {
	return podName + "-certs"
}

// clusterPodName generates a cluster pod's name from its pool's, as the API
// server would from a generateName. The operator names the pod itself,
// because the pod's labels, environment and certificates all carry its
// name.
func clusterPodName(pool *clusterpoolv1alpha1.ClusterPool) string {
	return pool.Name + "-" + utilrand.String(5)
}

// clusterPod returns a cluster pod of a pool, named name, in the cluster
// pods' namespace, owned by the pool, and held from scheduling until its
// own objects exist.
func clusterPod(pool *clusterpoolv1alpha1.ClusterPool, name, namespace string) *corev1.Pod {
	template := pool.Spec.Template
	labels := clusterPodLabels(pool.Name, name)
	labels[clusterpoolv1alpha1.LabelTemplateHash] = templateHash(template)
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:            name,
			Namespace:       namespace,
			Labels:          labels,
			OwnerReferences: []metav1.OwnerReference{poolOwnerReference(pool)},
		},
		Spec: corev1.PodSpec{
			SchedulingGates: []corev1.PodSchedulingGate{{Name: clusterpoolv1alpha1.SchedulingGateClusterPodObjects}},
			RestartPolicy:   corev1.RestartPolicyNever,
			Containers: []corev1.Container{{
				Name:            clusterPodContainer,
				Image:           template.Image,
				ImagePullPolicy: template.ImagePullPolicy,
				Args:            template.Args,
				Env:             append(append([]corev1.EnvVar{}, template.Env...), contractEnv(name, namespace)...),
				Ports: []corev1.ContainerPort{
					{Name: dockerPortName, ContainerPort: dockerPort, Protocol: corev1.ProtocolTCP},
					{Name: apiServerPortName, ContainerPort: apiServerPort, Protocol: corev1.ProtocolTCP},
				},
				Resources: corev1.ResourceRequirements{
					Requests: resourceList(template.Resources.Requests),
					Limits:   resourceList(template.Resources.Limits),
				},
				SecurityContext: &corev1.SecurityContext{Privileged: ptr.To(true)},
				ReadinessProbe: &corev1.Probe{
					ProbeHandler: corev1.ProbeHandler{
						Exec: &corev1.ExecAction{Command: []string{"test", "-f", readyMarker}},
					},
					PeriodSeconds: 2,
				},
				VolumeMounts: []corev1.VolumeMount{
					{Name: dockerDataVolume, MountPath: dockerDataRoot},
					{Name: certsVolume, MountPath: certsMountPath, ReadOnly: true},
				},
			}},
			Volumes: []corev1.Volume{
				{
					Name: dockerDataVolume,
					VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{
						SizeLimit: ptr.To(template.DockerStorage.SizeLimit),
					}},
				},
				{
					Name: certsVolume,
					VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{
						SecretName:  certsSecretName(name),
						DefaultMode: ptr.To[int32](0o400),
					}},
				},
			},
			// A cluster pod talks to no API server but its own kind
			// cluster's, and needs no variables for the Services beside it.
			AutomountServiceAccountToken: ptr.To(false),
			EnableServiceLinks:           ptr.To(false),
		},
	}
}

// contractEnv returns the environment variables the cluster pod image
// contract gives a cluster pod.
func contractEnv(name, namespace string) []corev1.EnvVar {
	return []corev1.EnvVar{
		{Name: envServiceDNSName, Value: serviceDNSName(name, namespace)},
		{Name: envClusterName, Value: kindClusterName},
		{Name: envDockerPort, Value: strconv.Itoa(dockerPort)},
		{Name: envAPIServerPort, Value: strconv.Itoa(apiServerPort)},
	}
}

// poolOwnerReference makes a pool the controller of a cluster pod.
func poolOwnerReference(pool *clusterpoolv1alpha1.ClusterPool) metav1.OwnerReference {
	return *metav1.NewControllerRef(pool, clusterpoolv1alpha1.GroupVersion.WithKind("ClusterPool"))
}

// resourceList turns amounts of CPU and memory into a resource list, which
// is nil when neither is set.
func resourceList(amounts clusterpoolv1alpha1.ResourceAmounts) corev1.ResourceList {
	list := corev1.ResourceList{}
	if amounts.CPU != nil {
		list[corev1.ResourceCPU] = *amounts.CPU
	}
	if amounts.Memory != nil {
		list[corev1.ResourceMemory] = *amounts.Memory
	}
	if len(list) == 0 {
		return nil
	}
	return list
}

// caSecretName names the Secret of a cluster pod that holds its CAs' keys,
// which only the operator reads.
func caSecretName(podName string) string {
	return podName + "-ca"
}

// clusterPodLabels returns the labels of a cluster pod and of each object
// made for it. The cluster pod's own label selects it alone.
func clusterPodLabels(poolName, podName string) map[string]string {
	return map[string]string{
		clusterpoolv1alpha1.LabelPool:       poolName,
		clusterpoolv1alpha1.LabelClusterPod: podName,
	}
}

// ownedByClusterPod returns the metadata of an object made for a cluster
// pod: in its namespace, with its labels, owned by it, so deleting the pod
// deletes the object.
func ownedByClusterPod(pod *corev1.Pod, name string) metav1.ObjectMeta {
	return metav1.ObjectMeta{
		Name:      name,
		Namespace: pod.Namespace,
		Labels:    clusterPodLabels(pod.Labels[clusterpoolv1alpha1.LabelPool], pod.Name),
		OwnerReferences: []metav1.OwnerReference{
			*metav1.NewControllerRef(pod, corev1.SchemeGroupVersion.WithKind("Pod")),
		},
	}
}

// clusterPodService returns a cluster pod's Service, of its name, for its
// Docker and API server ports.
func clusterPodService(pod *corev1.Pod) *corev1.Service {
	return &corev1.Service{
		ObjectMeta: ownedByClusterPod(pod, pod.Name),
		Spec: corev1.ServiceSpec{
			Selector: map[string]string{clusterpoolv1alpha1.LabelClusterPod: pod.Name},
			Ports: []corev1.ServicePort{
				{Name: dockerPortName, Port: dockerPort, TargetPort: intstr.FromString(dockerPortName), Protocol: corev1.ProtocolTCP},
				{Name: apiServerPortName, Port: apiServerPort, TargetPort: intstr.FromString(apiServerPortName), Protocol: corev1.ProtocolTCP},
			},
		},
	}
}

// sessionNameLabel is the label Educates puts on a session's workshop pod,
// naming the session. A claim is named after its session, so the label
// picks out its claimant's workshop pod.
const sessionNameLabel = "training.educates.dev/session.name"

// clusterPodNetworkPolicy returns a cluster pod's NetworkPolicy, of its
// name, which polices the pod's ingress. While the pod is unclaimed it has
// no rule, so it admits nothing. Once the pod is bound to a claim, it
// admits the claimant's workshop pod alone: pods in the claim's namespace
// labelled with the claim's name as their session's, on the Docker and API
// server ports.
func clusterPodNetworkPolicy(pod *corev1.Pod) *networkingv1.NetworkPolicy {
	policy := &networkingv1.NetworkPolicy{
		ObjectMeta: ownedByClusterPod(pod, pod.Name),
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: metav1.LabelSelector{
				MatchLabels: map[string]string{clusterpoolv1alpha1.LabelClusterPod: pod.Name},
			},
			PolicyTypes: []networkingv1.PolicyType{networkingv1.PolicyTypeIngress},
		},
	}
	namespace, name := pod.Labels[clusterpoolv1alpha1.LabelClaimNamespace], pod.Labels[clusterpoolv1alpha1.LabelClaimName]
	if namespace == "" || name == "" {
		return policy
	}
	policy.Spec.Ingress = []networkingv1.NetworkPolicyIngressRule{{
		From: []networkingv1.NetworkPolicyPeer{{
			NamespaceSelector: &metav1.LabelSelector{
				MatchLabels: map[string]string{corev1.LabelMetadataName: namespace},
			},
			PodSelector: &metav1.LabelSelector{
				MatchLabels: map[string]string{sessionNameLabel: name},
			},
		}},
		Ports: []networkingv1.NetworkPolicyPort{
			{Protocol: ptr.To(corev1.ProtocolTCP), Port: ptr.To(intstr.FromInt32(dockerPort))},
			{Protocol: ptr.To(corev1.ProtocolTCP), Port: ptr.To(intstr.FromInt32(apiServerPort))},
		},
	}}
	return policy
}
