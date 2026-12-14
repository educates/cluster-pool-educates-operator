package e2e

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	utilrand "k8s.io/apimachinery/pkg/util/rand"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

const (
	// poolName names the suite's pool of the base cluster pod image.
	poolName = "e2e-base"

	// environmentName names the suite's WorkshopEnvironment, and so its
	// workshop namespace, as Educates names one after the other.
	environmentName = "lab-e2e-w01"

	educatesAPIVersion = "training.educates.dev/v1beta1"
)

// ensurePool makes the suite's pool, one warm cluster pod of the base image
// and at most two, and waits until its cluster pod is warm.
func ensurePool() {
	GinkgoHelper()

	pool := &clusterpoolv1alpha1.ClusterPool{
		ObjectMeta: metav1.ObjectMeta{Name: poolName},
		Spec: clusterpoolv1alpha1.ClusterPoolSpec{
			Warm:    1,
			Maximum: 2,
			Template: clusterpoolv1alpha1.ClusterPodTemplate{
				Image: clusterPodImage,
				// kind loads the image into the node: nothing is pulled.
				ImagePullPolicy: corev1.PullNever,
				Resources: clusterpoolv1alpha1.ClusterPodResources{
					Requests: clusterpoolv1alpha1.ResourceAmounts{CPU: quantity("500m"), Memory: quantity("1Gi")},
					Limits:   clusterpoolv1alpha1.ResourceAmounts{CPU: quantity("2"), Memory: quantity("3Gi")},
				},
				DockerStorage: clusterpoolv1alpha1.DockerStorage{SizeLimit: resource.MustParse("8Gi")},
			},
		},
	}
	if err := k8sClient.Create(ctx, pool); err != nil {
		Expect(apierrors.IsAlreadyExists(err)).To(BeTrue(), "create the pool %s: %v", poolName, err)
	}
	waitForWarmCount()
}

// waitForWarmCount waits until the pool keeps its warm count of ready,
// unclaimed cluster pods, and has none starting or claimed.
func waitForWarmCount() {
	GinkgoHelper()

	Eventually(func(g Gomega) {
		pool := &clusterpoolv1alpha1.ClusterPool{}
		g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: poolName}, pool)).To(Succeed())
		g.Expect(pool.Status).To(countWarm(pool.Spec.Warm))
	}, e2eTimeout, e2eInterval).Should(Succeed(), "the pool %s keeps its warm count", poolName)
}

// countWarm matches a pool's status that counts warm cluster pods and none
// starting or claimed.
func countWarm(warm int32) OmegaMatcher {
	return And(
		HaveField("WarmPods", warm),
		HaveField("StartingPods", int32(0)),
		HaveField("ClaimedPods", int32(0)),
	)
}

// session is a live session as Educates makes one: a WorkshopSession of the
// suite's WorkshopEnvironment, and the session's namespace, named after it.
type session struct {
	name string
}

// newSession makes a live session of the suite's workshop environment, with
// a name of its own, and its namespace. It makes the workshop namespace and
// its WorkshopEnvironment where missing.
func newSession() *session {
	GinkgoHelper()

	s := &session{name: environmentName + "-s" + utilrand.String(5)}

	ensureNamespace(environmentName)
	ensureEducatesObject("WorkshopEnvironment", environmentName, map[string]any{
		"workshop": map[string]any{"name": "lab-e2e"},
	})
	ensureEducatesObject("WorkshopSession", s.name, map[string]any{
		"workshop":    map[string]any{"name": "lab-e2e"},
		"environment": map[string]any{"name": environmentName},
	})
	ensureNamespace(s.name)
	return s
}

// claim makes the session's claim on the suite's pool, in the workshop
// namespace, as Educates makes a Workshop's session object, and returns it.
// Educates adopts a session object into the session's namespace, with
// kopf.adopt, which makes the namespace the object's controller and blocks
// the owner's deletion on it, so the claim goes when the namespace does.
func (s *session) claim() *clusterpoolv1alpha1.ClusterClaim {
	GinkgoHelper()

	namespace := &corev1.Namespace{}
	Expect(k8sClient.Get(ctx, client.ObjectKey{Name: s.name}, namespace)).To(Succeed())
	claim := &clusterpoolv1alpha1.ClusterClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name:      s.name,
			Namespace: environmentName,
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion:         "v1",
				Kind:               "Namespace",
				Name:               namespace.Name,
				UID:                namespace.UID,
				Controller:         ptr.To(true),
				BlockOwnerDeletion: ptr.To(true),
			}},
		},
		Spec: clusterpoolv1alpha1.ClusterClaimSpec{Pool: poolName},
	}
	Expect(k8sClient.Create(ctx, claim)).To(Succeed())
	return claim
}

// end deletes what is left of the session: its namespace, as Educates does
// when a session ends, and its WorkshopSession.
func (s *session) end() {
	GinkgoHelper()

	Expect(client.IgnoreNotFound(k8sClient.Delete(ctx,
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: s.name}}))).To(Succeed())
	session := &unstructured.Unstructured{}
	session.SetAPIVersion(educatesAPIVersion)
	session.SetKind("WorkshopSession")
	session.SetName(s.name)
	Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, session))).To(Succeed())
}

// waitForReadyClaim waits until a claim is Ready, with its Secret written,
// and returns it.
func waitForReadyClaim(claim *clusterpoolv1alpha1.ClusterClaim) *clusterpoolv1alpha1.ClusterClaim {
	GinkgoHelper()

	live := &clusterpoolv1alpha1.ClusterClaim{}
	Eventually(func(g Gomega) {
		g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(claim), live)).To(Succeed())
		g.Expect(live.Status.Phase).To(Equal(clusterpoolv1alpha1.ClusterClaimReady),
			"the claim's conditions: %+v", live.Status.Conditions)
		g.Expect(live.Status.ClusterPod).NotTo(BeEmpty())
		g.Expect(live.Status.SecretName).NotTo(BeEmpty())
	}, e2eTimeout, e2eInterval).Should(Succeed(), "the claim %s becomes Ready", claim.Name)
	return live
}

// gone reports whether an object no longer exists.
func gone(obj client.Object) func() bool {
	key := client.ObjectKeyFromObject(obj)
	return func() bool {
		return apierrors.IsNotFound(k8sClient.Get(ctx, key, obj.DeepCopyObject().(client.Object)))
	}
}

// ensureNamespace makes a namespace unless it exists, and waits until it is
// active.
func ensureNamespace(name string) {
	GinkgoHelper()

	namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}
	if err := k8sClient.Create(ctx, namespace); err != nil {
		Expect(apierrors.IsAlreadyExists(err)).To(BeTrue(), "create the namespace %s: %v", name, err)
	}
	Eventually(func(g Gomega) {
		g.Expect(k8sClient.Get(ctx, client.ObjectKey{Name: name}, namespace)).To(Succeed())
		g.Expect(namespace.Status.Phase).To(Equal(corev1.NamespaceActive))
	}, e2eTimeout, e2eInterval).Should(Succeed(), "the namespace %s is active", name)
}

// ensureEducatesObject makes a cluster-scoped Educates object of a kind,
// name and spec, unless one of its name exists.
func ensureEducatesObject(kind, name string, spec map[string]any) {
	GinkgoHelper()

	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": educatesAPIVersion,
		"kind":       kind,
		"metadata":   map[string]any{"name": name},
		"spec":       spec,
	}}
	if err := k8sClient.Create(ctx, obj); err != nil {
		Expect(apierrors.IsAlreadyExists(err)).To(BeTrue(), "create the %s %s: %v", kind, name, err)
	}
}

// quantity parses a resource quantity.
func quantity(s string) *resource.Quantity {
	return ptr.To(resource.MustParse(s))
}
