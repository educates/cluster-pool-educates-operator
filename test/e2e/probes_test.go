package e2e

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// sessionNameLabel is the label Educates puts on a session's workshop pod,
// naming the session, which the cluster pod's NetworkPolicy admits.
const sessionNameLabel = "training.educates.dev/session.name"

// probe is a pod the suite runs to completion in the workshop namespace, as
// a session's workshop pod would run there, and whose log and exit it reads.
type probe struct {
	pod *corev1.Pod
}

// newProbe returns a pod in the workshop namespace, of the base cluster pod
// image for its docker, kubectl and nc, that runs a shell script and ends.
func newProbe(name, script string) *probe {
	return &probe{pod: &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: environmentName},
		Spec: corev1.PodSpec{
			RestartPolicy: corev1.RestartPolicyNever,
			// Neither the e2e cluster's credentials nor its Services: the
			// pod reaches only what the claim's Secret names.
			AutomountServiceAccountToken:  ptr.To(false),
			EnableServiceLinks:            ptr.To(false),
			TerminationGracePeriodSeconds: ptr.To[int64](1),
			Containers: []corev1.Container{{
				Name:            "probe",
				Image:           clusterPodImage,
				ImagePullPolicy: corev1.PullNever,
				Command:         []string{"sh", "-c", script},
			}},
		},
	}}
}

// asSessionPod labels the pod as the session's workshop pod and gives it the
// claim's Secret as a Workshop that claims a cluster does: the kubeconfig
// as the session's, Docker's certificates where DOCKER_CERT_PATH points,
// and DOCKER_HOST from the Secret, with TLS verified.
func (p *probe) asSessionPod(sessionName, secretName string) *probe {
	p.pod.Labels = map[string]string{sessionNameLabel: sessionName}
	container := &p.pod.Spec.Containers[0]
	container.Env = []corev1.EnvVar{
		{Name: "DOCKER_HOST", ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{
			LocalObjectReference: corev1.LocalObjectReference{Name: secretName},
			Key:                  "DOCKER_HOST",
		}}},
		{Name: "DOCKER_TLS_VERIFY", Value: "1"},
		{Name: "DOCKER_CERT_PATH", Value: "/opt/cluster-pod/docker"},
		{Name: "KUBECONFIG", Value: "/opt/kubeconfig/config"},
	}
	container.VolumeMounts = []corev1.VolumeMount{
		{Name: "cluster-pod-kubeconfig", MountPath: "/opt/kubeconfig", ReadOnly: true},
		{Name: "cluster-pod-docker", MountPath: "/opt/cluster-pod/docker", ReadOnly: true},
	}
	p.pod.Spec.Volumes = []corev1.Volume{
		{Name: "cluster-pod-kubeconfig", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{
			SecretName: secretName,
			Items:      []corev1.KeyToPath{{Key: "kubeconfig", Path: "config"}},
		}}},
		{Name: "cluster-pod-docker", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{
			SecretName: secretName,
			Items: []corev1.KeyToPath{
				{Key: "ca.pem", Path: "ca.pem"},
				{Key: "cert.pem", Path: "cert.pem"},
				{Key: "key.pem", Path: "key.pem"},
			},
		}}},
	}
	return p
}

// run creates the pod, waits until it ends, and returns its phase and its
// log. The pod is deleted when the spec ends.
func (p *probe) run() (corev1.PodPhase, string) {
	GinkgoHelper()

	Expect(k8sClient.Create(ctx, p.pod)).To(Succeed())
	DeferCleanup(func() {
		Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, p.pod))).To(Succeed())
	})

	live := &corev1.Pod{}
	Eventually(func(g Gomega) {
		g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(p.pod), live)).To(Succeed())
		g.Expect(live.Status.Phase).To(BeElementOf(corev1.PodSucceeded, corev1.PodFailed),
			"the pod %s ends; its status: %+v", p.pod.Name, live.Status.ContainerStatuses)
	}, e2eTimeout, e2eInterval).Should(Succeed())

	log, err := clientset.CoreV1().Pods(p.pod.Namespace).GetLogs(p.pod.Name, &corev1.PodLogOptions{}).Do(ctx).Raw()
	Expect(err).NotTo(HaveOccurred())
	GinkgoWriter.Printf("The pod %s ended %s, logging:\n%s\n", p.pod.Name, live.Status.Phase, log)
	return live.Status.Phase, string(log)
}
