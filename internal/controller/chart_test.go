package controller

import (
	"bytes"
	"errors"
	"io"
	"os/exec"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

// educatesAggregationLabel is the label whose ClusterRoles Educates
// aggregates into its session manager's ClusterRole.
const educatesAggregationLabel = "rbac.educates.dev/extends-workshop-permissions"

// sessionManager is the user Educates' session manager runs as, which
// creates a Workshop's session objects.
const sessionManager = "system:serviceaccount:educates:session-manager"

var _ = Describe("The chart's ClusterRole for Educates' session manager", func() {
	var created []client.Object

	BeforeEach(func() {
		ensureNamespaceExists(workshopNamespace)
	})

	AfterEach(func() {
		for _, obj := range created {
			Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, obj))).To(Succeed())
		}
		created = nil
		cleanup()
	})

	It("lets the session manager create, read and delete ClusterClaims, with no other grant", func() {
		var aggregated []rbacv1.ClusterRole
		for _, role := range renderedClusterRoles() {
			if role.Labels[educatesAggregationLabel] == "true" {
				aggregated = append(aggregated, role)
			}
		}
		Expect(aggregated).To(HaveLen(1), "one ClusterRole carries Educates' aggregation label")
		role := &aggregated[0]
		role.ResourceVersion = ""
		Expect(k8sClient.Create(ctx, role)).To(Succeed())
		created = append(created, role)

		// envtest runs no aggregation controller, so the test binds the
		// role to the session manager as Educates' aggregated ClusterRole
		// would grant it.
		binding := &rbacv1.ClusterRoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "educates-session-manager-stand-in"},
			RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "ClusterRole", Name: role.Name},
			Subjects: []rbacv1.Subject{{
				Kind: rbacv1.ServiceAccountKind, Namespace: "educates", Name: "session-manager",
			}},
		}
		Expect(k8sClient.Create(ctx, binding)).To(Succeed())
		created = append(created, binding)

		asSessionManager := impersonating(sessionManager)
		claim := newClaim("lab-kagent-w01-s017", "kagent")
		Eventually(func() error {
			return asSessionManager.Create(ctx, claim)
		}, pollTimeout, pollInterval).Should(Succeed())
		Expect(asSessionManager.Get(ctx, clientKey(claim), &clusterpoolv1alpha1.ClusterClaim{})).To(Succeed())
		Expect(asSessionManager.List(ctx, &clusterpoolv1alpha1.ClusterClaimList{}, client.InNamespace(workshopNamespace))).To(Succeed())
		Expect(asSessionManager.Delete(ctx, claim)).To(Succeed())

		// Nothing else: not the pools, nor the Secrets the operator writes.
		Expect(asSessionManager.List(ctx, &clusterpoolv1alpha1.ClusterPoolList{})).To(Satisfy(apierrors.IsForbidden))
		Expect(asSessionManager.List(ctx, &corev1.SecretList{}, client.InNamespace(workshopNamespace))).To(Satisfy(apierrors.IsForbidden))
	})
})

// renderedClusterRoles renders the chart as `helm install` would, and
// returns the ClusterRoles in it.
func renderedClusterRoles() []rbacv1.ClusterRole {
	GinkgoHelper()

	var roles []rbacv1.ClusterRole
	for _, document := range renderedChart() {
		if document["kind"] != "ClusterRole" {
			continue
		}
		var role rbacv1.ClusterRole
		Expect(runtime.DefaultUnstructuredConverter.FromUnstructured(document, &role)).To(Succeed())
		roles = append(roles, role)
	}
	return roles
}

// renderedChart renders the chart as `helm install` would, with the given
// `--set` values, and returns its documents.
func renderedChart(values ...string) []map[string]any {
	GinkgoHelper()

	helm, err := exec.LookPath("helm")
	Expect(err).NotTo(HaveOccurred(), "the chart's specs need helm")
	chart := filepath.Join("..", "..", "charts", "cluster-pool-educates-operator")
	args := []string{"template", "cluster-pool", chart, "--namespace", "cluster-pool-system"}
	for _, value := range values {
		args = append(args, "--set", value)
	}
	var stdout, stderr bytes.Buffer
	render := exec.CommandContext(ctx, helm, args...)
	render.Stdout, render.Stderr = &stdout, &stderr
	Expect(render.Run()).To(Succeed(), stderr.String())

	var documents []map[string]any
	decoder := utilyaml.NewYAMLOrJSONDecoder(&stdout, 4096)
	for {
		var document map[string]any
		err := decoder.Decode(&document)
		if errors.Is(err, io.EOF) {
			return documents
		}
		Expect(err).NotTo(HaveOccurred())
		if document != nil {
			documents = append(documents, document)
		}
	}
}

// impersonating returns a client that acts as the given user.
func impersonating(user string) client.Client {
	GinkgoHelper()

	config := rest.CopyConfig(cfg)
	config.Impersonate = rest.ImpersonationConfig{UserName: user}
	impersonated, err := client.New(config, client.Options{Scheme: k8sClient.Scheme()})
	Expect(err).NotTo(HaveOccurred())
	return impersonated
}
