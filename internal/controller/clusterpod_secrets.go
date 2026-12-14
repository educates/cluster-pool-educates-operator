package controller

import (
	"context"
	"fmt"
	"net"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"

	"github.com/jorgemoralespou/cluster-pool-educates-operator/internal/pki"
)

// The keys of a cluster pod's CA Secret, which only the operator reads: the
// certificates and keys of the pod's two CAs, PEM.
const (
	caSecretKeyDockerCACert = "docker-ca.pem"
	caSecretKeyDockerCAKey  = "docker-ca-key.pem"
	caSecretKeyKindCACert   = "kind-ca.crt"
	caSecretKeyKindCAKey    = "kind-ca.key"
)

// clusterPodCAs are the two CAs of a cluster pod: one for Docker's TLS, and
// one the kind cluster takes as its own.
type clusterPodCAs struct {
	docker *pki.KeyPair
	kind   *pki.KeyPair
}

// ensureClusterPodSecrets creates a cluster pod's two Secrets, the one
// holding its CAs and the one it mounts, if they are missing. The CAs'
// Secret is made first and the mounted one from it, so once the mounted
// Secret exists both do.
func (r *ClusterPoolReconciler) ensureClusterPodSecrets(ctx context.Context, pod *corev1.Pod) error {
	name := types.NamespacedName{Namespace: pod.Namespace, Name: certsSecretName(pod.Name)}
	if exists, err := r.secretExists(ctx, name); exists || err != nil {
		return err
	}

	cas, err := r.ensureCASecret(ctx, pod)
	if err != nil {
		return err
	}
	secret, err := certsSecret(pod, cas)
	if err != nil {
		return err
	}
	if err := r.Create(ctx, secret); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("create the Secret %s: %w", secret.Name, err)
	}
	return nil
}

// secretExists reports whether a Secret exists. A Secret missing from the
// cache is looked for on the API server before it is reported missing, so
// a Secret just created is not minted again.
func (r *ClusterPoolReconciler) secretExists(ctx context.Context, name types.NamespacedName) (bool, error) {
	err := r.Get(ctx, name, &corev1.Secret{})
	if apierrors.IsNotFound(err) {
		err = r.APIReader.Get(ctx, name, &corev1.Secret{})
	}
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	return err == nil, err
}

// ensureCASecret returns a cluster pod's CAs, minting them into the CAs'
// Secret if it is missing.
func (r *ClusterPoolReconciler) ensureCASecret(ctx context.Context, pod *corev1.Pod) (*clusterPodCAs, error) {
	name := types.NamespacedName{Namespace: pod.Namespace, Name: caSecretName(pod.Name)}
	secret := &corev1.Secret{}
	err := r.APIReader.Get(ctx, name, secret)
	if err == nil {
		return parseCASecret(secret)
	}
	if !apierrors.IsNotFound(err) {
		return nil, err
	}

	cas, err := mintClusterPodCAs(pod.Name)
	if err != nil {
		return nil, err
	}
	secret, err = caSecret(pod, cas)
	if err != nil {
		return nil, err
	}
	err = r.Create(ctx, secret)
	if apierrors.IsAlreadyExists(err) {
		if err := r.APIReader.Get(ctx, name, secret); err != nil {
			return nil, err
		}
		return parseCASecret(secret)
	}
	if err != nil {
		return nil, fmt.Errorf("create the Secret %s: %w", secret.Name, err)
	}
	return cas, nil
}

// mintClusterPodCAs mints the two CAs of a cluster pod.
func mintClusterPodCAs(podName string) (*clusterPodCAs, error) {
	docker, err := pki.NewCA(podName + " Docker CA")
	if err != nil {
		return nil, err
	}
	kind, err := pki.NewCA(podName + " kind CA")
	if err != nil {
		return nil, err
	}
	return &clusterPodCAs{docker: docker, kind: kind}, nil
}

// caSecret returns the Secret holding a cluster pod's CAs.
func caSecret(pod *corev1.Pod, cas *clusterPodCAs) (*corev1.Secret, error) {
	dockerKey, err := cas.docker.KeyPEM()
	if err != nil {
		return nil, err
	}
	kindKey, err := cas.kind.KeyPEM()
	if err != nil {
		return nil, err
	}
	return &corev1.Secret{
		ObjectMeta: ownedByClusterPod(pod, caSecretName(pod.Name)),
		Type:       corev1.SecretTypeOpaque,
		Data: map[string][]byte{
			caSecretKeyDockerCACert: cas.docker.CertificatePEM(),
			caSecretKeyDockerCAKey:  dockerKey,
			caSecretKeyKindCACert:   cas.kind.CertificatePEM(),
			caSecretKeyKindCAKey:    kindKey,
		},
	}, nil
}

// parseCASecret parses the CAs a cluster pod's CA Secret holds.
func parseCASecret(secret *corev1.Secret) (*clusterPodCAs, error) {
	docker, err := pki.ParseKeyPair(secret.Data[caSecretKeyDockerCACert], secret.Data[caSecretKeyDockerCAKey])
	if err != nil {
		return nil, fmt.Errorf("the Docker CA in the Secret %s: %w", secret.Name, err)
	}
	kind, err := pki.ParseKeyPair(secret.Data[caSecretKeyKindCACert], secret.Data[caSecretKeyKindCAKey])
	if err != nil {
		return nil, fmt.Errorf("the kind CA in the Secret %s: %w", secret.Name, err)
	}
	return &clusterPodCAs{docker: docker, kind: kind}, nil
}

// certsSecret returns the Secret a cluster pod mounts, as the cluster pod
// image contract has it: the Docker CA's certificate, a Docker server
// certificate the Docker CA signs for the pod's Service, and the kind
// cluster's CA with its key, which kubeadm signs the API server's
// certificate with.
func certsSecret(pod *corev1.Pod, cas *clusterPodCAs) (*corev1.Secret, error) {
	server, err := cas.docker.SignServer(
		[]string{
			serviceDNSName(pod.Name, pod.Namespace),
			pod.Name + "." + pod.Namespace + ".svc",
			pod.Name + "." + pod.Namespace,
			pod.Name,
			"localhost",
		},
		[]net.IP{net.IPv4(127, 0, 0, 1)},
	)
	if err != nil {
		return nil, err
	}
	serverKey, err := server.KeyPEM()
	if err != nil {
		return nil, err
	}
	kindKey, err := cas.kind.KeyPEM()
	if err != nil {
		return nil, err
	}
	return &corev1.Secret{
		ObjectMeta: ownedByClusterPod(pod, certsSecretName(pod.Name)),
		Type:       corev1.SecretTypeOpaque,
		Data: map[string][]byte{
			secretKeyDockerCACert:     cas.docker.CertificatePEM(),
			secretKeyDockerServerCert: server.CertificatePEM(),
			secretKeyDockerServerKey:  serverKey,
			secretKeyKindCACert:       cas.kind.CertificatePEM(),
			secretKeyKindCAKey:        kindKey,
		},
	}, nil
}
