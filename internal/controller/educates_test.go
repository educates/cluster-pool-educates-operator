package controller

import (
	"maps"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Fixtures standing in for Educates, which envtest does not run: a test
// creates the WorkshopEnvironments and WorkshopSessions Educates would,
// from the CRDs vendored in testdata/crds/educates.

const (
	educatesAPIVersion = "training.educates.dev/v1beta1"

	// holdFinalizer keeps an object a test deletes, being deleted, as
	// Educates' own finalizers keep it while Educates tears it down.
	holdFinalizer = "test.clusterpool.operators.educates.dev/hold"
)

// ensureLiveSession makes a live session of a workshop environment, as
// Educates does before it creates the session's objects: the workshop
// namespace, its WorkshopEnvironment and the WorkshopSession. It makes
// what is not already there.
func ensureLiveSession(environment, session string) {
	GinkgoHelper()

	ensureNamespaceExists(environment)
	ensureWorkshopEnvironment(environment)
	ensureWorkshopSession(session, environment)
}

// ensureWorkshopEnvironment creates a WorkshopEnvironment unless it exists,
// and returns it.
func ensureWorkshopEnvironment(name string) *unstructured.Unstructured {
	GinkgoHelper()

	return ensureEducatesObject(&unstructured.Unstructured{Object: map[string]any{
		"apiVersion": educatesAPIVersion,
		"kind":       "WorkshopEnvironment",
		"metadata":   map[string]any{"name": name},
		"spec": map[string]any{
			"workshop": map[string]any{"name": "lab-kagent"},
		},
	}})
}

// ensureWorkshopSession creates a WorkshopSession of a workshop
// environment unless it exists, and returns it.
func ensureWorkshopSession(name, environment string) *unstructured.Unstructured {
	GinkgoHelper()

	return ensureEducatesObject(&unstructured.Unstructured{Object: map[string]any{
		"apiVersion": educatesAPIVersion,
		"kind":       "WorkshopSession",
		"metadata":   map[string]any{"name": name},
		"spec": map[string]any{
			"workshop":    map[string]any{"name": "lab-kagent"},
			"environment": map[string]any{"name": environment},
		},
	}})
}

// ensureEducatesObject creates an Educates object unless one of its name
// exists, and returns the one there.
func ensureEducatesObject(obj *unstructured.Unstructured) *unstructured.Unstructured {
	GinkgoHelper()

	if err := k8sClient.Create(ctx, obj); err != nil {
		Expect(apierrors.IsAlreadyExists(err)).To(BeTrue(), "got %v", err)
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(obj), obj)).To(Succeed())
	}
	return obj
}

// markBeingDeleted deletes an Educates object that a finalizer holds, so it
// stays, being deleted.
func markBeingDeleted(obj *unstructured.Unstructured) {
	GinkgoHelper()

	patch := client.MergeFrom(obj.DeepCopy())
	obj.SetFinalizers(append(obj.GetFinalizers(), holdFinalizer))
	Expect(k8sClient.Patch(ctx, obj, patch)).To(Succeed())
	Expect(k8sClient.Delete(ctx, obj)).To(Succeed())
}

// cleanupEducates deletes every WorkshopEnvironment and WorkshopSession,
// releasing those a test holds being deleted.
func cleanupEducates() {
	GinkgoHelper()

	for _, kind := range []string{"WorkshopSessionList", "WorkshopEnvironmentList"} {
		list := &unstructured.UnstructuredList{}
		list.SetAPIVersion(educatesAPIVersion)
		list.SetKind(kind)
		Expect(k8sClient.List(ctx, list)).To(Succeed())
		for i := range list.Items {
			obj := &list.Items[i]
			if len(obj.GetFinalizers()) > 0 {
				patch := client.MergeFrom(obj.DeepCopy())
				obj.SetFinalizers(nil)
				Expect(client.IgnoreNotFound(k8sClient.Patch(ctx, obj, patch))).To(Succeed())
			}
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, obj))).To(Succeed())
		}
	}
}

// labelNamespace sets a namespace's labels, beside the one Kubernetes sets
// to its name, creating the namespace if it does not exist.
func labelNamespace(name string, labels map[string]string) {
	GinkgoHelper()

	ensureNamespaceExists(name)
	namespace := &corev1.Namespace{}
	Expect(k8sClient.Get(ctx, types.NamespacedName{Name: name}, namespace)).To(Succeed())
	patch := client.MergeFrom(namespace.DeepCopy())
	namespace.Labels = map[string]string{"kubernetes.io/metadata.name": name}
	maps.Copy(namespace.Labels, labels)
	Expect(k8sClient.Patch(ctx, namespace, patch)).To(Succeed())
}
