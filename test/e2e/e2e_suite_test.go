// Package e2e is the end-to-end suite: it checks, on a kind cluster running
// the operator from its chart, what the envtest suite cannot, since envtest
// runs no kubelet, no network plugin and no garbage collector. A session's
// pod given a claim's Secret uses its cluster pod's kind cluster and Docker,
// whose node runs the Kubernetes version the cluster pod image is for; a pod
// without the session's label is refused by the cluster pod's
// NetworkPolicy; a claim, its Secret and its cluster pod go with the
// session's namespace; and the sweep deletes a cluster pod whose claim went
// without its release.
//
// Educates itself is not installed, only its WorkshopEnvironment and
// WorkshopSession CRDs: the suite makes the objects Educates would, as the
// envtest suite does.
//
// It is not part of `make test`. `make e2e` creates the kind cluster, loads
// the images, installs the chart and the two CRDs, and runs it. The suite
// reads the cluster's kubeconfig from the file E2E_KUBECONFIG names, and no
// other, and skips when it names none. E2E_CLUSTER_POD_IMAGE names the base
// cluster pod image the pool runs, and E2E_KUBERNETES_VERSION the Kubernetes
// version it is for, as 1.37.
package e2e

import (
	"context"
	"os"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clusterpoolv1alpha1 "github.com/educates/cluster-pool-educates-operator/api/v1alpha1"
)

// What makes a good test here is what makes one in the envtest suite: it
// asserts on what a Platform administrator or a Workshop author could
// observe, which objects exist, what they hold, what a session's pod can
// reach and what statuses and events say, and never on how a reconciler
// works.

const (
	// clusterPodNamespace is the cluster pods' namespace, the chart's
	// default, which `make e2e` keeps.
	clusterPodNamespace = "cluster-pool-pods"

	// Real controllers, a garbage collector and a kubelet work on their
	// own schedule, and a cluster pod takes about half a minute to be
	// ready, so waits are generous.
	e2eTimeout  = 5 * time.Minute
	e2eInterval = 2 * time.Second
)

var (
	ctx       context.Context
	cancel    context.CancelFunc
	k8sClient client.Client
	clientset *kubernetes.Clientset

	// clusterPodImage is the base cluster pod image, which the pool runs
	// and the suite's own pods run for its docker, kubectl and nc.
	clusterPodImage string

	// kubernetesVersion is the Kubernetes version clusterPodImage is for,
	// its major and minor version alone, as 1.37.
	kubernetesVersion string
)

func TestE2E(t *testing.T) {
	if os.Getenv("E2E_KUBECONFIG") == "" {
		t.Skip("E2E_KUBECONFIG names no kubeconfig; `make e2e` runs this suite on a kind cluster of its own")
	}
	RegisterFailHandler(Fail)
	RunSpecs(t, "End-to-end Suite")
}

var _ = BeforeSuite(func() {
	ctx, cancel = context.WithCancel(context.Background())

	clusterPodImage = os.Getenv("E2E_CLUSTER_POD_IMAGE")
	Expect(clusterPodImage).NotTo(BeEmpty(), "E2E_CLUSTER_POD_IMAGE must name the base cluster pod image loaded into the cluster")
	kubernetesVersion = os.Getenv("E2E_KUBERNETES_VERSION")
	Expect(kubernetesVersion).To(MatchRegexp(`^[0-9]+\.[0-9]+$`),
		"E2E_KUBERNETES_VERSION must name the Kubernetes version of the base cluster pod image, as 1.37")

	Expect(clusterpoolv1alpha1.AddToScheme(scheme.Scheme)).To(Succeed())

	// The kubeconfig file alone, never the default loading rules, so the
	// suite can only reach the cluster made for it.
	cfg, err := clientcmd.BuildConfigFromFlags("", os.Getenv("E2E_KUBECONFIG"))
	Expect(err).NotTo(HaveOccurred())

	k8sClient, err = client.New(cfg, client.Options{Scheme: scheme.Scheme})
	Expect(err).NotTo(HaveOccurred())
	clientset, err = kubernetes.NewForConfig(cfg)
	Expect(err).NotTo(HaveOccurred())

	ensurePool()
})

var _ = AfterSuite(func() {
	if cancel != nil {
		cancel()
	}
})
