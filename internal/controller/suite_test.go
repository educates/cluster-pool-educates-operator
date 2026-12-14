package controller

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

// What makes a good test here. It asserts on what a Platform administrator
// or a Workshop author could observe: which objects exist, in which
// namespace, owned by what, holding what, and what statuses, conditions and
// events say. It does not assert how a reconciler is structured or how many
// API calls it makes. A test that survives a rewrite of a controller's
// internals and fails when placement, binding or lifecycle changes is the
// one worth having.
//
// The reconcilers under envtest are the primary seam. envtest runs an API
// server and etcd, but no kubelet and no garbage collector: a test marks a
// cluster pod ready by writing its status, and asserts ownership through
// owner references, not through deletion.

var (
	ctx       context.Context
	cancel    context.CancelFunc
	testEnv   *envtest.Environment
	cfg       *rest.Config
	k8sClient client.Client

	// operatorCfg connects as the operator's own user, apart from the
	// specs' admin, so an admission policy can tell the operator's requests
	// from a spec's.
	operatorCfg *rest.Config
)

func TestControllers(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Controller Suite")
}

var _ = BeforeSuite(func() {
	logf.SetLogger(zap.New(zap.WriteTo(GinkgoWriter), zap.UseDevMode(true)))

	ctx, cancel = context.WithCancel(context.TODO())

	Expect(clusterpoolv1alpha1.AddToScheme(scheme.Scheme)).To(Succeed())

	By("bootstrapping the test environment")
	testEnv = &envtest.Environment{
		CRDDirectoryPaths: []string{
			// The chart's crds/ holds this operator's CRDs: there is no
			// kustomize tree.
			filepath.Join("..", "..", "charts", "cluster-pool-educates-operator", "crds"),
			// Educates' WorkshopEnvironment and WorkshopSession, which a
			// test creates in place of Educates.
			filepath.Join("testdata", "crds", "educates"),
		},
		ErrorIfCRDPathMissing: true,
	}

	if dir := firstFoundEnvTestBinaryDir(); dir != "" {
		testEnv.BinaryAssetsDirectory = dir
	}

	var err error
	cfg, err = testEnv.Start()
	Expect(err).NotTo(HaveOccurred())
	Expect(cfg).NotTo(BeNil())

	k8sClient, err = client.New(cfg, client.Options{Scheme: scheme.Scheme})
	Expect(err).NotTo(HaveOccurred())
	Expect(k8sClient).NotTo(BeNil())

	operator, err := testEnv.AddUser(envtest.User{Name: operatorUser, Groups: []string{"system:masters"}}, cfg)
	Expect(err).NotTo(HaveOccurred())
	operatorCfg = operator.Config()

	keepHeldPoolFromOperator()
})

var _ = AfterSuite(func() {
	By("tearing down the test environment")
	cancel()
	Eventually(func() error {
		return testEnv.Stop()
	}, time.Minute, time.Second).Should(Succeed())
})

// firstFoundEnvTestBinaryDir finds the API server binaries that
// `make setup-envtest` downloads, so the suite also runs from an IDE, which
// does not set KUBEBUILDER_ASSETS.
func firstFoundEnvTestBinaryDir() string {
	basePath := filepath.Join("..", "..", "bin", "k8s")
	entries, err := os.ReadDir(basePath)
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		if entry.IsDir() {
			return filepath.Join(basePath, entry.Name())
		}
	}
	return ""
}
