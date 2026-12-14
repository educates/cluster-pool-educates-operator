package controller

import (
	"context"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/util/retry"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crconfig "sigs.k8s.io/controller-runtime/pkg/config"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

// Fixtures for driving the reconcilers under envtest.
//
// envtest is an API server with no kubelet, no scheduler and no garbage
// collector. A test stands in for the kubelet by writing a cluster pod's
// status, and deletes by hand what the garbage collector would.

const (
	// clusterPodNamespace stands in for the namespace the chart creates for
	// the cluster pods.
	clusterPodNamespace = "cluster-pool-pods"

	pollTimeout  = 10 * time.Second
	pollInterval = 100 * time.Millisecond

	// testReleaseTimeout and testSweepInterval are the release timeout and
	// the sweep's interval the specs run the operator with, short so that
	// no spec waits out the chart's two minutes and one minute.
	testReleaseTimeout = 4 * time.Second
	testSweepInterval  = time.Second
)

// startManager runs the operator's controllers, as cmd/main.go wires them,
// as the operator's own user, until the returned stop function is called.
func startManager() (stop func()) {
	GinkgoHelper()

	ensureNamespaceExists(clusterPodNamespace)
	ensureNamespaceExists(workshopNamespace)

	options := OperatorOptions{
		ClusterPodNamespace: clusterPodNamespace,
		ReleaseTimeout:      testReleaseTimeout,
		SweepInterval:       testSweepInterval,
	}
	skipNameValidation := true
	mgr, err := ctrl.NewManager(operatorCfg, ctrl.Options{
		Scheme:     k8sClient.Scheme(),
		Cache:      CacheOptions(options),
		Metrics:    metricsserver.Options{BindAddress: "0"},
		Controller: crconfig.Controller{SkipNameValidation: &skipNameValidation},
	})
	Expect(err).NotTo(HaveOccurred())
	Expect(SetupWithManager(mgr, options)).To(Succeed())

	mgrCtx, mgrCancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		defer GinkgoRecover()
		done <- mgr.Start(mgrCtx)
	}()

	return func() {
		mgrCancel()
		Eventually(done, 10*time.Second).Should(Receive())
	}
}

// ensureNamespaceExists creates a namespace if it is not already there.
func ensureNamespaceExists(name string) {
	GinkgoHelper()

	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}
	if err := k8sClient.Create(ctx, ns); err != nil {
		Expect(apierrors.IsAlreadyExists(err)).To(BeTrue())
	}
}

// cleanup deletes every pool and claim and, since envtest runs no garbage
// collector, everything their cluster pods and claims own. The operator is
// stopped by then, so cleanup takes its finalizer off each claim, as a
// forced deletion would. Namespaces stay: envtest never finishes deleting
// one.
func cleanup() {
	GinkgoHelper()

	claims := &clusterpoolv1alpha1.ClusterClaimList{}
	Expect(k8sClient.List(ctx, claims)).To(Succeed())
	for i := range claims.Items {
		forceDelete(&claims.Items[i])
	}
	Expect(k8sClient.DeleteAllOf(ctx, &corev1.Secret{}, client.InNamespace(workshopNamespace))).To(Succeed())

	Expect(k8sClient.DeleteAllOf(ctx, &clusterpoolv1alpha1.ClusterPool{})).To(Succeed())
	inNamespace := client.InNamespace(clusterPodNamespace)
	for _, obj := range []client.Object{
		&corev1.Pod{}, &corev1.Secret{}, &networkingv1.NetworkPolicy{},
	} {
		Expect(k8sClient.DeleteAllOf(ctx, obj, inNamespace)).To(Succeed())
	}
	// Services have no deletecollection.
	services := &corev1.ServiceList{}
	Expect(k8sClient.List(ctx, services, inNamespace)).To(Succeed())
	for i := range services.Items {
		Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, &services.Items[i]))).To(Succeed())
	}

	cleanupEducates()
}

// forceDelete deletes a claim without waiting for the operator, as
// `kubectl delete --force` with its finalizers removed does.
func forceDelete(claim *clusterpoolv1alpha1.ClusterClaim) {
	GinkgoHelper()

	live := &clusterpoolv1alpha1.ClusterClaim{}
	err := k8sClient.Get(ctx, clientKey(claim), live)
	if apierrors.IsNotFound(err) {
		return
	}
	Expect(err).NotTo(HaveOccurred())
	if len(live.Finalizers) > 0 {
		live.Finalizers = nil
		Expect(client.IgnoreNotFound(k8sClient.Update(ctx, live))).To(Succeed())
	}
	Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, live))).To(Succeed())
}

// quantity parses a resource quantity.
func quantity(s string) *resource.Quantity {
	q := resource.MustParse(s)
	return &q
}

// newPool returns a pool of the given sizes with a small template.
func newPool(name string, warm, maximum int32) *clusterpoolv1alpha1.ClusterPool {
	return &clusterpoolv1alpha1.ClusterPool{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: clusterpoolv1alpha1.ClusterPoolSpec{
			Warm:    warm,
			Maximum: maximum,
			Template: clusterpoolv1alpha1.ClusterPodTemplate{
				Image: "registry.example/cluster-pod:v1",
				DockerStorage: clusterpoolv1alpha1.DockerStorage{
					SizeLimit: *quantity("12Gi"),
				},
			},
		},
	}
}

// getPool re-reads a pool.
func getPool(name string) *clusterpoolv1alpha1.ClusterPool {
	GinkgoHelper()

	pool := &clusterpoolv1alpha1.ClusterPool{}
	Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name}, pool)).To(Succeed())
	return pool
}

// updatePool changes a pool's live version as change does.
func updatePool(name string, change func(*clusterpoolv1alpha1.ClusterPool)) {
	GinkgoHelper()

	Expect(retry.RetryOnConflict(retry.DefaultRetry, func() error {
		pool := &clusterpoolv1alpha1.ClusterPool{}
		if err := k8sClient.Get(ctx, types.NamespacedName{Name: name}, pool); err != nil {
			return err
		}
		change(pool)
		return k8sClient.Update(ctx, pool)
	})).To(Succeed())
}

// clusterPodsOf lists the cluster pods a pool owns, by owner reference.
func clusterPodsOf(pool *clusterpoolv1alpha1.ClusterPool) []corev1.Pod {
	GinkgoHelper()

	pods := &corev1.PodList{}
	Expect(k8sClient.List(ctx, pods, client.InNamespace(clusterPodNamespace))).To(Succeed())
	var owned []corev1.Pod
	for _, pod := range pods.Items {
		if isControlledBy(&pod, pool.UID) {
			owned = append(owned, pod)
		}
	}
	return owned
}

// isControlledBy reports whether an object's controller is the object of
// the given UID.
func isControlledBy(obj metav1.Object, uid types.UID) bool {
	owner := metav1.GetControllerOf(obj)
	return owner != nil && owner.UID == uid
}

// eventuallyClusterPods waits until a pool owns the given number of
// cluster pods, and returns them.
func eventuallyClusterPods(pool *clusterpoolv1alpha1.ClusterPool, count int) []corev1.Pod {
	GinkgoHelper()

	var pods []corev1.Pod
	Eventually(func() []corev1.Pod {
		pods = clusterPodsOf(pool)
		return pods
	}, pollTimeout, pollInterval).Should(HaveLen(count))
	return pods
}

// consistentlyClusterPods checks that a pool keeps the given number of
// cluster pods, no more.
func consistentlyClusterPods(pool *clusterpoolv1alpha1.ClusterPool, count int) {
	GinkgoHelper()

	Consistently(func() []corev1.Pod {
		return clusterPodsOf(pool)
	}, 2*time.Second, pollInterval).Should(HaveLen(count))
}

// clientKey returns an object's key.
func clientKey(obj client.Object) types.NamespacedName {
	return client.ObjectKeyFromObject(obj)
}
