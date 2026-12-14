package e2e

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

// sessionScript is what the session's pod runs: kubectl and docker against
// the cluster pod, each retried for a while, since a network plugin may
// take a moment to admit a pod that has just started.
const sessionScript = `
retry() { n=0; until "$@"; do n=$((n + 1)); [ "$n" -lt 15 ] || return 1; sleep 2; done; }
retry kubectl get nodes --no-headers --request-timeout=10s || exit 1
retry docker version --format 'docker server {{.Server.Version}}' || exit 1
`

var _ = Describe("A claimed cluster", Ordered, func() {
	var (
		s      *session
		claim  *clusterpoolv1alpha1.ClusterClaim
		secret *corev1.Secret
	)

	BeforeAll(func() {
		s = newSession()
		claim = waitForReadyClaim(s.claim())
		secret = &corev1.Secret{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: claim.Namespace, Name: claim.Status.SecretName}, secret)).To(Succeed())
	})

	AfterAll(func() {
		s.end()
	})

	It("serves kubectl and docker over TLS to the session's pod, given the claim's Secret", func() {
		host := serviceDNSName(claim.Status.ClusterPod)

		By("naming the cluster pod's Service in the Secret, over TLS on both ports")
		Expect(string(secret.Data["DOCKER_HOST"])).To(Equal("tcp://" + host + ":2376"))
		kubeconfig, err := clientcmd.Load(secret.Data["kubeconfig"])
		Expect(err).NotTo(HaveOccurred())
		Expect(kubeconfig.Clusters).To(HaveEach(HaveField("Server", "https://"+host+":6443")))

		By("running kubectl get nodes and docker version in the session's pod")
		phase, log := newProbe(s.name+"-session", sessionScript).asSessionPod(s.name, secret.Name).run()
		Expect(phase).To(Equal(corev1.PodSucceeded))
		// The kind cluster in a cluster pod is named session, so its node is
		// session-control-plane, unlike the e2e cluster's own node.
		Expect(log).To(MatchRegexp(`(?m)^session-control-plane +Ready `))
		Expect(log).To(MatchRegexp(`(?m)^docker server [0-9]+\.`))
	})
})

// serviceDNSName is the DNS name of a cluster pod's Service, which the
// claim's Secret names.
func serviceDNSName(clusterPod string) string {
	return clusterPod + "." + clusterPodNamespace + ".svc.cluster.local"
}
