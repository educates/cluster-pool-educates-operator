package controller

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"slices"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var _ = Describe("A cluster pod's certificates", func() {
	var stopManager func()

	BeforeEach(func() {
		stopManager = startManager()
	})

	AfterEach(func() {
		stopManager()
		cleanup()
	})

	It("are a Docker server certificate from the pod's own Docker CA naming its Service, and the pod's own kind cluster CA, in the Secret it mounts", func() {
		pool := newPool("certs", 2, 2)
		Expect(k8sClient.Create(ctx, pool)).To(Succeed())
		pods := eventuallyClusterPods(pool, 2)

		var dockerCAs, kindCAs []*x509.Certificate
		for _, pod := range pods {
			mounted := eventuallyMountedSecret(&pod)

			dockerCA := parseCertificate(mounted.Data["docker-ca.pem"])
			Expect(dockerCA.IsCA).To(BeTrue(), "docker-ca.pem is a CA")

			// Docker's server certificate is signed by the Docker CA, for
			// the DNS name the pod's Service has, and its key is the one
			// beside it.
			server := parseCertificate(mounted.Data["docker-server-cert.pem"])
			roots := x509.NewCertPool()
			roots.AddCert(dockerCA)
			_, err := server.Verify(x509.VerifyOptions{
				Roots:     roots,
				DNSName:   pod.Name + ".cluster-pool-pods.svc.cluster.local",
				KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
			})
			Expect(err).NotTo(HaveOccurred())
			_, err = tls.X509KeyPair(mounted.Data["docker-server-cert.pem"], mounted.Data["docker-server-key.pem"])
			Expect(err).NotTo(HaveOccurred())

			// The kind cluster's CA, with its key, which kubeadm signs the
			// API server's certificate with.
			kindCA := parseCertificate(mounted.Data["kind-ca.crt"])
			Expect(kindCA.IsCA).To(BeTrue(), "kind-ca.crt is a CA")
			Expect(kindCA.KeyUsage & x509.KeyUsageCertSign).NotTo(BeZero())
			_, err = tls.X509KeyPair(mounted.Data["kind-ca.crt"], mounted.Data["kind-ca.key"])
			Expect(err).NotTo(HaveOccurred())
			Expect(kindCA.Equal(dockerCA)).To(BeFalse(), "Docker and the kind cluster have CAs of their own")

			// The pod's other Secret holds the keys of both CAs, for the
			// operator to sign the claimant's client certificates with.
			other := otherSecretOf(&pod, mounted.Name)
			Expect(holdsKeyOf(other, mounted.Data["docker-ca.pem"])).To(BeTrue(), "the Docker CA's key")
			Expect(holdsKeyOf(other, mounted.Data["kind-ca.crt"])).To(BeTrue(), "the kind cluster CA's key")

			dockerCAs = append(dockerCAs, dockerCA)
			kindCAs = append(kindCAs, kindCA)
		}

		Expect(dockerCAs[0].Equal(dockerCAs[1])).To(BeFalse(), "each cluster pod has a Docker CA of its own")
		Expect(kindCAs[0].Equal(kindCAs[1])).To(BeFalse(), "each cluster pod has a kind cluster CA of its own")
	})

	It("include no client certificate, in any Secret", func() {
		pool := newPool("no-clients", 2, 2)
		Expect(k8sClient.Create(ctx, pool)).To(Succeed())
		for _, pod := range eventuallyClusterPods(pool, 2) {
			eventuallyMountedSecret(&pod)
			Eventually(func() []corev1.Secret {
				return secretsOwnedBy(&pod)
			}, pollTimeout, pollInterval).Should(HaveLen(2))
		}

		secrets := &corev1.SecretList{}
		Expect(k8sClient.List(ctx, secrets)).To(Succeed())
		var leaves int
		for _, secret := range secrets.Items {
			for key, value := range secret.Data {
				for _, cert := range certificatesIn(value) {
					if cert.IsCA {
						continue
					}
					leaves++
					Expect(cert.ExtKeyUsage).NotTo(BeEmpty(),
						"%s/%s %s has no extended key usage, so it serves any purpose", secret.Namespace, secret.Name, key)
					Expect(cert.ExtKeyUsage).NotTo(ContainElement(x509.ExtKeyUsageClientAuth),
						"%s/%s %s is a client certificate", secret.Namespace, secret.Name, key)
					Expect(cert.ExtKeyUsage).NotTo(ContainElement(x509.ExtKeyUsageAny),
						"%s/%s %s serves any purpose", secret.Namespace, secret.Name, key)
				}
			}
		}
		Expect(leaves).To(Equal(2), "the two Docker server certificates are the only leaves")
	})
})

// eventuallyMountedSecret waits until the Secret a cluster pod mounts holds
// its certificates, and returns it.
func eventuallyMountedSecret(pod *corev1.Pod) *corev1.Secret {
	GinkgoHelper()

	name := types.NamespacedName{
		Namespace: pod.Namespace,
		Name:      volumeMountedAt(pod, "/etc/cluster-pod/certs").Secret.SecretName,
	}
	secret := &corev1.Secret{}
	Eventually(func(g Gomega) {
		g.Expect(k8sClient.Get(ctx, name, secret)).To(Succeed())
		g.Expect(secret.Data).To(HaveKey("docker-ca.pem"))
	}, pollTimeout, pollInterval).Should(Succeed())
	Expect(secret.Data).To(HaveLen(5))
	Expect(secret.Data).To(SatisfyAll(
		HaveKey("docker-ca.pem"),
		HaveKey("docker-server-cert.pem"),
		HaveKey("docker-server-key.pem"),
		HaveKey("kind-ca.crt"),
		HaveKey("kind-ca.key"),
	))
	return secret
}

// otherSecretOf returns the Secret a cluster pod owns besides the named one.
func otherSecretOf(pod *corev1.Pod, name string) *corev1.Secret {
	GinkgoHelper()

	var others []corev1.Secret
	Eventually(func() []corev1.Secret {
		others = slices.DeleteFunc(secretsOwnedBy(pod), func(secret corev1.Secret) bool {
			return secret.Name == name
		})
		return others
	}, pollTimeout, pollInterval).Should(HaveLen(1))
	secret := &corev1.Secret{}
	Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(&others[0]), secret)).To(Succeed())
	return secret
}

// holdsKeyOf reports whether a Secret holds the private key of a
// certificate.
func holdsKeyOf(secret *corev1.Secret, certPEM []byte) bool {
	for _, value := range secret.Data {
		if _, err := tls.X509KeyPair(certPEM, value); err == nil {
			return true
		}
	}
	return false
}

// parseCertificate parses the one PEM certificate a value holds.
func parseCertificate(value []byte) *x509.Certificate {
	GinkgoHelper()

	certs := certificatesIn(value)
	Expect(certs).To(HaveLen(1))
	return certs[0]
}

// certificatesIn parses every PEM certificate a value holds.
func certificatesIn(value []byte) []*x509.Certificate {
	GinkgoHelper()

	var certs []*x509.Certificate
	for {
		var block *pem.Block
		block, value = pem.Decode(value)
		if block == nil {
			return certs
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		Expect(err).NotTo(HaveOccurred())
		certs = append(certs, cert)
	}
}
