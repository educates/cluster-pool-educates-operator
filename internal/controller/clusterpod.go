package controller

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	utilrand "k8s.io/apimachinery/pkg/util/rand"
	"k8s.io/utils/ptr"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

const (
	// clusterPodContainer names a cluster pod's one container.
	clusterPodContainer = "cluster"

	// dockerDataVolume names the emptyDir Docker's data root is on.
	dockerDataVolume = "docker-data"
)

// clusterPodName generates a cluster pod's name from its pool's, as the API
// server would from a generateName. The operator names the pod itself,
// because the pod's labels, environment and certificates all carry its
// name.
func clusterPodName(pool *clusterpoolv1alpha1.ClusterPool) string {
	return pool.Name + "-" + utilrand.String(5)
}

// clusterPod returns a cluster pod of a pool, named name, in the cluster
// pods' namespace, owned by the pool.
func clusterPod(pool *clusterpoolv1alpha1.ClusterPool, name, namespace string) *corev1.Pod {
	template := pool.Spec.Template
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:            name,
			Namespace:       namespace,
			Labels:          map[string]string{clusterpoolv1alpha1.LabelPool: pool.Name},
			OwnerReferences: []metav1.OwnerReference{poolOwnerReference(pool)},
		},
		Spec: corev1.PodSpec{
			RestartPolicy: corev1.RestartPolicyNever,
			Containers: []corev1.Container{{
				Name:            clusterPodContainer,
				Image:           template.Image,
				ImagePullPolicy: template.ImagePullPolicy,
				Args:            template.Args,
				Env:             template.Env,
				Resources: corev1.ResourceRequirements{
					Requests: resourceList(template.Resources.Requests),
					Limits:   resourceList(template.Resources.Limits),
				},
				SecurityContext: &corev1.SecurityContext{Privileged: ptr.To(true)},
				VolumeMounts: []corev1.VolumeMount{
					{Name: dockerDataVolume, MountPath: dockerDataRoot},
				},
			}},
			Volumes: []corev1.Volume{{
				Name: dockerDataVolume,
				VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{
					SizeLimit: ptr.To(template.DockerStorage.SizeLimit),
				}},
			}},
		},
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
