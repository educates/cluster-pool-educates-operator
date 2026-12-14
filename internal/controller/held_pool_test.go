package controller

import (
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

// A pool whose cluster pods the operator may not delete. A pool retires a
// cluster pod that failed, or is of an older template, as soon as its
// reconciler sees it, so what a claim does with such a pod in the moment
// before is hard to see. An admission policy refusing the operator's
// deletes of the held pool's cluster pods keeps such a pod there.

const (
	// operatorUser is the user the operator runs as in the specs.
	operatorUser = "cluster-pool-operator"

	// heldPool names the pool whose cluster pods the operator may not
	// delete.
	heldPool = "held"
)

// keepHeldPoolFromOperator installs a ValidatingAdmissionPolicy refusing
// the operator's user any delete of a cluster pod of the held pool, and
// waits until the API server enforces it. Every other user may delete
// them, so cleanup does.
func keepHeldPoolFromOperator() {
	GinkgoHelper()

	policy := &admissionregistrationv1.ValidatingAdmissionPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "keep-held-pool-from-operator"},
		Spec: admissionregistrationv1.ValidatingAdmissionPolicySpec{
			FailurePolicy: ptr.To(admissionregistrationv1.Fail),
			MatchConstraints: &admissionregistrationv1.MatchResources{
				ResourceRules: []admissionregistrationv1.NamedRuleWithOperations{{
					RuleWithOperations: admissionregistrationv1.RuleWithOperations{
						Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Delete},
						Rule: admissionregistrationv1.Rule{
							APIGroups:   []string{""},
							APIVersions: []string{"v1"},
							Resources:   []string{"pods"},
						},
					},
				}},
			},
			MatchConditions: []admissionregistrationv1.MatchCondition{{
				Name:       "by-the-operator",
				Expression: fmt.Sprintf("request.userInfo.username == %q", operatorUser),
			}},
			Validations: []admissionregistrationv1.Validation{{
				Expression: fmt.Sprintf("!has(oldObject.metadata.labels) || !(%[1]q in oldObject.metadata.labels) || "+
					"oldObject.metadata.labels[%[1]q] != %[2]q", clusterpoolv1alpha1.LabelPool, heldPool),
				Message: "the operator may not delete a cluster pod of the held pool",
				Reason:  ptr.To(metav1.StatusReasonForbidden),
			}},
		},
	}
	Expect(k8sClient.Create(ctx, policy)).To(Succeed())
	Expect(k8sClient.Create(ctx, &admissionregistrationv1.ValidatingAdmissionPolicyBinding{
		ObjectMeta: metav1.ObjectMeta{Name: policy.Name},
		Spec: admissionregistrationv1.ValidatingAdmissionPolicyBindingSpec{
			PolicyName:        policy.Name,
			ValidationActions: []admissionregistrationv1.ValidationAction{admissionregistrationv1.Deny},
		},
	})).To(Succeed())

	// The policy is enforced once the operator's delete, in dry run, of a
	// pod of the held pool is refused.
	ensureNamespaceExists(clusterPodNamespace)
	probe := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "held-pool-probe",
			Namespace: clusterPodNamespace,
			Labels:    map[string]string{clusterpoolv1alpha1.LabelPool: heldPool},
		},
		Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "probe", Image: "registry.example/probe"}}},
	}
	Expect(k8sClient.Create(ctx, probe)).To(Succeed())
	operator, err := client.New(operatorCfg, client.Options{Scheme: k8sClient.Scheme()})
	Expect(err).NotTo(HaveOccurred())
	Eventually(func() error {
		return operator.Delete(ctx, probe, client.DryRunAll)
	}, pollTimeout, pollInterval).Should(Satisfy(apierrors.IsForbidden))
	Expect(k8sClient.Delete(ctx, probe)).To(Succeed())
}
