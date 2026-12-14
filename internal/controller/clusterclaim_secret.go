package controller

import (
	"context"
	"fmt"
	"net"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

// The claim's Secret, which its claimant's session mounts: the suffix its
// name takes after the claim's, and its keys.
const (
	claimSecretSuffix = "-cluster"

	// claimSecretKeyKubeconfig holds a kubeconfig for the kind cluster.
	claimSecretKeyKubeconfig = "kubeconfig"
	// claimSecretKeyDockerCA, claimSecretKeyDockerCert and
	// claimSecretKeyDockerKey hold the Docker client's files, named as
	// Docker looks for them in DOCKER_CERT_PATH.
	claimSecretKeyDockerCA   = "ca.pem"
	claimSecretKeyDockerCert = "cert.pem"
	claimSecretKeyDockerKey  = "key.pem"
	// claimSecretKeyDockerHost holds where Docker listens, as the Docker
	// client takes it from DOCKER_HOST.
	claimSecretKeyDockerHost = "DOCKER_HOST"
)

const (
	// kindAdminUser and kindAdminGroup are the user and group of the
	// claimant's certificate for the kind cluster. kubeadm binds the group
	// to cluster-admin.
	kindAdminUser  = "cluster-pool-admin"
	kindAdminGroup = "kubeadm:cluster-admins"

	// dockerClientName is the common name of the claimant's Docker client
	// certificate. Docker checks only that its CA signed it.
	dockerClientName = "docker-client"

	// kubeconfigName names the kubeconfig's cluster and context as kind
	// names its own, and its user after them.
	kubeconfigName     = "kind-" + kindClusterName
	kubeconfigUserName = kubeconfigName + "-admin"
)

// readClaimSecret reads from the API server the Secret of the name a
// claim's Secret takes, or returns nil when there is none, and reports
// whether the claim controls it. The operator caches Secrets only in the
// cluster pods' namespace.
func (r *ClusterClaimReconciler) readClaimSecret(ctx context.Context, claim *clusterpoolv1alpha1.ClusterClaim) (
	*corev1.Secret, bool, error) {
	secret := &corev1.Secret{}
	err := r.APIReader.Get(ctx, types.NamespacedName{Namespace: claim.Namespace, Name: claimSecretName(claim)}, secret)
	switch {
	case apierrors.IsNotFound(err):
		return nil, false, nil
	case err != nil:
		return nil, false, fmt.Errorf("read the Secret %s: %w", claimSecretName(claim), err)
	}
	return secret, metav1.IsControlledBy(secret, claim), nil
}

// claimSecretName names a claim's Secret, apart from the session's own
// objects, which take the session's name.
func claimSecretName(claim *clusterpoolv1alpha1.ClusterClaim) string {
	return claim.Name + claimSecretSuffix
}

// claimSecret mints the claimant's client certificates for a cluster pod,
// with the pod's CAs, and returns the claim's Secret holding them, owned by
// the claim.
func claimSecret(claim *clusterpoolv1alpha1.ClusterClaim, pod *corev1.Pod, cas *clusterPodCAs) (*corev1.Secret, error) {
	admin, err := cas.kind.SignClient(kindAdminUser, []string{kindAdminGroup})
	if err != nil {
		return nil, err
	}
	adminKey, err := admin.KeyPEM()
	if err != nil {
		return nil, err
	}
	docker, err := cas.docker.SignClient(dockerClientName, nil)
	if err != nil {
		return nil, err
	}
	dockerKey, err := docker.KeyPEM()
	if err != nil {
		return nil, err
	}

	host := serviceDNSName(pod.Name, pod.Namespace)
	config := clientcmdapi.NewConfig()
	config.Clusters[kubeconfigName] = &clientcmdapi.Cluster{
		Server:                   "https://" + net.JoinHostPort(host, strconv.Itoa(apiServerPort)),
		CertificateAuthorityData: cas.kind.CertificatePEM(),
	}
	config.AuthInfos[kubeconfigUserName] = &clientcmdapi.AuthInfo{
		ClientCertificateData: admin.CertificatePEM(),
		ClientKeyData:         adminKey,
	}
	config.Contexts[kubeconfigName] = &clientcmdapi.Context{
		Cluster:  kubeconfigName,
		AuthInfo: kubeconfigUserName,
	}
	config.CurrentContext = kubeconfigName
	kubeconfig, err := clientcmd.Write(*config)
	if err != nil {
		return nil, fmt.Errorf("write the kubeconfig: %w", err)
	}

	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      claimSecretName(claim),
			Namespace: claim.Namespace,
			Labels:    clusterPodLabels(pod.Labels[clusterpoolv1alpha1.LabelPool], pod.Name),
			OwnerReferences: []metav1.OwnerReference{
				*metav1.NewControllerRef(claim, clusterpoolv1alpha1.GroupVersion.WithKind("ClusterClaim")),
			},
		},
		Type: corev1.SecretTypeOpaque,
		Data: map[string][]byte{
			claimSecretKeyKubeconfig: kubeconfig,
			claimSecretKeyDockerCA:   cas.docker.CertificatePEM(),
			claimSecretKeyDockerCert: docker.CertificatePEM(),
			claimSecretKeyDockerKey:  dockerKey,
			claimSecretKeyDockerHost: []byte("tcp://" + net.JoinHostPort(host, strconv.Itoa(dockerPort))),
		},
	}, nil
}

// readCAs reads the CAs of a cluster pod from its CA Secret.
func (c *clusterPods) readCAs(ctx context.Context, pod *corev1.Pod) (*clusterPodCAs, error) {
	secret := &corev1.Secret{}
	name := types.NamespacedName{Namespace: pod.Namespace, Name: caSecretName(pod.Name)}
	if err := c.apiReader.Get(ctx, name, secret); err != nil {
		return nil, fmt.Errorf("read the CAs of the cluster pod %s: %w", pod.Name, err)
	}
	return parseCASecret(secret)
}
