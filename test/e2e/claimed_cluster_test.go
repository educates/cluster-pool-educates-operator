package e2e

import (
	"fmt"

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

	It("refuses a pod in the workshop namespace without the session's label, on both ports", func() {
		host := serviceDNSName(claim.Status.ClusterPod)

		By("reaching both ports from a pod labelled with the session's name, the same way")
		phase, log := newProbe(s.name+"-labelled", reachScript(host)).asSessionPod(s.name, secret.Name).run()
		Expect(phase).To(Equal(corev1.PodSucceeded))
		Expect(log).To(ContainSubstring("port 2376 reached=yes"))
		Expect(log).To(ContainSubstring("port 6443 reached=yes"))

		By("reaching neither port from a pod without the label")
		phase, log = newProbe(s.name+"-unlabelled", reachScript(host)).run()
		Expect(phase).To(Equal(corev1.PodSucceeded))
		Expect(log).To(ContainSubstring("port 2376 reached=no"))
		Expect(log).To(ContainSubstring("port 6443 reached=no"))
	})
})

// reachScript is what a pod runs to learn whether it reaches the cluster
// pod's Service on the Docker and API server ports: a TCP connection to
// each, tried three times, after the name resolves.
func reachScript(host string) string {
	return fmt.Sprintf(`
host=%s
getent hosts "$host" || { echo "cannot resolve $host"; exit 1; }
for port in 2376 6443; do
  reached=no
  for i in 1 2 3; do
    if nc -z -w 5 "$host" "$port"; then reached=yes; break; fi
  done
  echo "port $port reached=$reached"
done
`, host)
}

// serviceDNSName is the DNS name of a cluster pod's Service, which the
// claim's Secret names.
func serviceDNSName(clusterPod string) string {
	return clusterPod + "." + clusterPodNamespace + ".svc.cluster.local"
}
