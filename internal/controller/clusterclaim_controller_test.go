package controller

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	eventsv1 "k8s.io/api/events/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

var _ = Describe("ClusterClaim", func() {
	var stopManager func()

	BeforeEach(func() {
		stopManager = startManager()
	})

	AfterEach(func() {
		stopManager()
		cleanup()
	})

	Describe("its API", func() {
		It("shows the claim's pool, phase and cluster pod to kubectl get", func() {
			pool := newPool("printed", 1, 1)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			claim := newClaim("lab-kagent-w01-s016", pool.Name)
			Expect(k8sClient.Create(ctx, claim)).To(Succeed())
			pod := eventuallyBoundClusterPod(claim)

			Eventually(func() map[string]string {
				return tableColumns("/apis/clusterpool.operators.educates.dev/v1alpha1/namespaces/" +
					workshopNamespace + "/clusterclaims/" + claim.Name)
			}, pollTimeout, pollInterval).Should(SatisfyAll(
				HaveKeyWithValue("Pool", "printed"),
				HaveKeyWithValue("Phase", "Bound"),
				HaveKeyWithValue("Cluster Pod", pod.Name),
			))
		})

		It("refuses a change to the claim's pool", func() {
			claim := newClaim("lab-kagent-w01-s012", "kagent")
			Expect(k8sClient.Create(ctx, claim)).To(Succeed())

			claim.Spec.Pool = "base"
			err := k8sClient.Update(ctx, claim)
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "got %v", err)
			Expect(err.Error()).To(ContainSubstring("pool cannot be changed"))
		})

		It("refuses a claim without a pool", func() {
			err := k8sClient.Create(ctx, newClaim("lab-kagent-w01-s013", ""))
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "got %v", err)
		})

		It("refuses a name longer than a session's, which labels its workshop pod", func() {
			err := k8sClient.Create(ctx, newClaim(strings.Repeat("s", 64), "kagent"))
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "got %v", err)
			Expect(k8sClient.Create(ctx, newClaim(strings.Repeat("s", 63), "kagent"))).To(Succeed())
		})
	})

	Describe("binding", func() {
		It("binds a ready unclaimed cluster pod before a starting one, recording the binding on the pod", func() {
			pool := newPool("ready-first", 2, 3)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			pods := eventuallyClusterPods(pool, 2)
			markReady(&pods[1])

			claim := newClaim("lab-kagent-w01-s001", pool.Name)
			Expect(k8sClient.Create(ctx, claim)).To(Succeed())

			pod := eventuallyBoundClusterPod(claim)
			Expect(pod.Name).To(Equal(pods[1].Name))
			Expect(pod.Labels).To(SatisfyAll(
				HaveKeyWithValue("clusterpool.operators.educates.dev/claim-namespace", workshopNamespace),
				HaveKeyWithValue("clusterpool.operators.educates.dev/claim-name", "lab-kagent-w01-s001"),
				HaveKeyWithValue("clusterpool.operators.educates.dev/claim-uid", string(claim.UID)),
			))

			Eventually(func(g Gomega) {
				status := getClaim(g, claim).Status
				g.Expect(status.ClusterPod).To(Equal(pods[1].Name))
				g.Expect(meta.IsStatusConditionTrue(status.Conditions, "Bound")).To(BeTrue())
			}, pollTimeout, pollInterval).Should(Succeed())
		})

		It("binds the oldest starting cluster pod when none is ready, rather than a newer one or a new one", func() {
			pool := newPool("oldest-starting", 1, 3)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			oldest := eventuallyClusterPods(pool, 1)[0]

			// Creation times have a resolution of a second.
			time.Sleep(time.Until(oldest.CreationTimestamp.Add(1100 * time.Millisecond)))
			pool = getPool(pool.Name)
			pool.Spec.Warm = 2
			Expect(k8sClient.Update(ctx, pool)).To(Succeed())
			eventuallyClusterPods(pool, 2)

			claim := newClaim("lab-kagent-w01-s002", pool.Name)
			Expect(k8sClient.Create(ctx, claim)).To(Succeed())

			Expect(eventuallyBoundClusterPod(claim).Name).To(Equal(oldest.Name))
		})

		DescribeTable("never binds an unclaimed cluster pod its pool retires, even before the pool deletes it",
			func(retire func(pool *clusterpoolv1alpha1.ClusterPool, pod *corev1.Pod)) {
				// The operator may not delete the held pool's cluster pods, so
				// the one the pool retires stays, as it is in the moment before
				// the pool's reconciler deletes it.
				pool := newPool(heldPool, 1, 2)
				Expect(k8sClient.Create(ctx, pool)).To(Succeed())
				retired := eventuallyClusterPods(pool, 1)[0]

				retire(pool, &retired)

				claim := newClaim("lab-kagent-w01-s023", pool.Name)
				Expect(k8sClient.Create(ctx, claim)).To(Succeed())
				pod := eventuallyBoundClusterPod(claim)
				Expect(pod.Name).NotTo(Equal(retired.Name))
				Consistently(func() []string {
					return podNames(boundClusterPods(claim))
				}, 2*time.Second, pollInterval).Should(Equal([]string{pod.Name}))
			},
			Entry("one that exited", func(_ *clusterpoolv1alpha1.ClusterPool, pod *corev1.Pod) {
				markExited(pod, 1, "kind: create cluster failed")
			}),
			Entry("one not ready within the startup timeout", func(pool *clusterpoolv1alpha1.ClusterPool, pod *corev1.Pod) {
				updatePool(pool.Name, func(pool *clusterpoolv1alpha1.ClusterPool) {
					pool.Spec.StartupTimeout = &metav1.Duration{Duration: time.Second}
				})
				// Creation times have a resolution of a second.
				time.Sleep(time.Until(pod.CreationTimestamp.Add(1100 * time.Millisecond)))
			}),
			Entry("one of an older template, ready", func(pool *clusterpoolv1alpha1.ClusterPool, pod *corev1.Pod) {
				markReady(pod)
				updatePool(pool.Name, func(pool *clusterpoolv1alpha1.ClusterPool) {
					pool.Spec.Template.Image = "registry.example/cluster-pod:v2"
				})
			}),
			Entry("one being deleted", func(_ *clusterpoolv1alpha1.ClusterPool, pod *corev1.Pod) {
				hold(pod)
				DeferCleanup(unhold, pod)
				Expect(k8sClient.Delete(ctx, pod)).To(Succeed())
			}),
		)

		It("binds a new cluster pod of its pool when none is unclaimed and the pool is below its maximum", func() {
			pool := newPool("on-demand", 0, 1)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			consistentlyClusterPods(pool, 0)

			claim := newClaim("lab-kagent-w01-s003", pool.Name)
			Expect(k8sClient.Create(ctx, claim)).To(Succeed())

			pod := eventuallyBoundClusterPod(claim)
			Expect(isControlledBy(pod, pool.UID)).To(BeTrue(), "the new cluster pod is the pool's")
			Expect(pod.Name).To(HavePrefix("on-demand-"))
			consistentlyClusterPods(pool, 1)

			// It has its own objects, as every cluster pod does.
			Eventually(func() []corev1.Secret {
				return secretsOwnedBy(pod)
			}, pollTimeout, pollInterval).Should(HaveLen(2))
			Eventually(func() []poolEvent {
				return poolEvents(pool)
			}, pollTimeout, pollInterval).Should(ContainElement(
				poolEvent{Type: corev1.EventTypeNormal, Reason: "ClusterPodCreated", ClusterPod: pod.Name}))
		})

		It("opens the bound pod's NetworkPolicy to the claimant's workshop pod alone, and the pool starts a replacement within its maximum", func() {
			pool := newPool("opened", 1, 2)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			eventuallyClusterPods(pool, 1)

			claim := newClaim("lab-kagent-w01-s009", pool.Name)
			Expect(k8sClient.Create(ctx, claim)).To(Succeed())
			pod := eventuallyBoundClusterPod(claim)

			claimant := map[string]string{"training.educates.dev/session.name": "lab-kagent-w01-s009"}
			Eventually(func(g Gomega) {
				policy := networkPolicyOf(g, pod)
				g.Expect(admits(policy, workshopNamespace, claimant, 2376)).To(BeTrue(), "Docker, from the claimant")
				g.Expect(admits(policy, workshopNamespace, claimant, 6443)).To(BeTrue(), "the API server, from the claimant")
			}, pollTimeout, pollInterval).Should(Succeed())

			policy := networkPolicyOf(Default, pod)
			Expect(admits(policy, workshopNamespace, claimant, 22)).To(BeFalse(), "another port")
			Expect(admits(policy, workshopNamespace, map[string]string{}, 2376)).To(BeFalse(), "an unlabelled pod of the workshop namespace")
			Expect(admits(policy, workshopNamespace,
				map[string]string{"training.educates.dev/session.name": "lab-kagent-w01-s010"}, 2376)).To(BeFalse(), "another session's workshop pod")
			Expect(admits(policy, "lab-kagent-w02", claimant, 2376)).To(BeFalse(), "a pod of another namespace with the claimant's label")
			Expect(admits(policy, clusterPodNamespace, claimant, 2376)).To(BeFalse(), "a pod of the cluster pods' namespace with the claimant's label")

			// The pool keeps its one warm pod beside the claimed one, and
			// that one's policy still admits nothing.
			var replacement *corev1.Pod
			Eventually(func(g Gomega) {
				pods := clusterPodsOf(pool)
				g.Expect(pods).To(HaveLen(2))
				unclaimed := unclaimedOf(pods)
				g.Expect(unclaimed).To(HaveLen(1))
				replacement = unclaimed[0]
			}, pollTimeout, pollInterval).Should(Succeed())
			Eventually(func(g Gomega) {
				g.Expect(admits(networkPolicyOf(g, replacement), workshopNamespace, claimant, 2376)).To(BeFalse())
			}, pollTimeout, pollInterval).Should(Succeed())
			consistentlyClusterPods(pool, 2)
		})
	})

	Describe("its Secret", func() {
		It("is written only once the bound pod is ready, owned by the claim, with a kubeconfig and Docker client certificates for that pod alone", func() {
			pool := newPool("secret", 1, 1)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			eventuallyClusterPods(pool, 1)

			claim := newClaim("lab-kagent-w01-s011", pool.Name)
			Expect(k8sClient.Create(ctx, claim)).To(Succeed())
			pod := eventuallyBoundClusterPod(claim)

			// No Secret while the pod starts: the session's pod mounts it,
			// so it waits until the cluster is ready.
			Eventually(func(g Gomega) {
				status := getClaim(g, claim).Status
				g.Expect(status.Phase).To(Equal(clusterpoolv1alpha1.ClusterClaimBound))
				g.Expect(meta.FindStatusCondition(status.Conditions, "Ready")).To(SatisfyAll(
					HaveField("Status", metav1.ConditionFalse),
					HaveField("Reason", "Starting"),
				))
			}, pollTimeout, pollInterval).Should(Succeed())
			Consistently(func() error {
				return k8sClient.Get(ctx, claimSecretKey(claim), &corev1.Secret{})
			}, 2*time.Second, pollInterval).Should(Satisfy(apierrors.IsNotFound))

			markReady(pod)

			secret := eventuallyClaimSecret(claim)
			Expect(isControlledBy(secret, claim.UID)).To(BeTrue(), "the Secret is owned by the claim")
			Expect(metav1.GetControllerOf(secret).Kind).To(Equal("ClusterClaim"))
			Expect(secret.Data).To(HaveLen(5))

			dns := pod.Name + ".cluster-pool-pods.svc.cluster.local"
			podSecret := eventuallyMountedSecret(pod)
			kindCA := parseCertificate(podSecret.Data["kind-ca.crt"])
			dockerCA := parseCertificate(podSecret.Data["docker-ca.pem"])

			// The kubeconfig reaches the kind cluster's API server through
			// the pod's Service, trusts the kind cluster's CA alone, and
			// signs in with a cluster-admin certificate that CA signed.
			kubeconfig, err := clientcmd.Load(secret.Data["kubeconfig"])
			Expect(err).NotTo(HaveOccurred())
			rest, err := clientcmd.NewDefaultClientConfig(*kubeconfig, nil).ClientConfig()
			Expect(err).NotTo(HaveOccurred())
			Expect(rest.Host).To(Equal("https://" + dns + ":6443"))
			Expect(parseCertificate(rest.CAData).Equal(kindCA)).To(BeTrue(), "the kubeconfig trusts the pod's kind cluster CA")
			admin := verifiedClientCertificate(rest.CertData, rest.KeyData, kindCA)
			Expect(admin.Subject.Organization).To(ContainElement("kubeadm:cluster-admins"))

			// Docker's client certificate, its key and the CA that signed
			// Docker's server certificate, and where Docker listens.
			Expect(parseCertificate(secret.Data["ca.pem"]).Equal(dockerCA)).To(BeTrue(), "ca.pem is the pod's Docker CA")
			docker := verifiedClientCertificate(secret.Data["cert.pem"], secret.Data["key.pem"], dockerCA)
			Expect(string(secret.Data["DOCKER_HOST"])).To(Equal("tcp://" + dns + ":2376"))

			// The client certificates and their keys are in this Secret
			// alone.
			all := &corev1.SecretList{}
			Expect(k8sClient.List(ctx, all)).To(Succeed())
			for _, other := range all.Items {
				if other.UID == secret.UID {
					continue
				}
				for key, value := range other.Data {
					for _, cert := range certificatesIn(value) {
						Expect(cert.Equal(admin) || cert.Equal(docker)).To(BeFalse(),
							"%s/%s %s holds a client certificate of the claim", other.Namespace, other.Name, key)
					}
					Expect(bytes.Contains(value, rest.KeyData)).To(BeFalse(),
						"%s/%s %s holds the admin key", other.Namespace, other.Name, key)
					Expect(bytes.Contains(value, secret.Data["key.pem"])).To(BeFalse(),
						"%s/%s %s holds the Docker client key", other.Namespace, other.Name, key)
				}
			}

			Eventually(func(g Gomega) {
				status := getClaim(g, claim).Status
				g.Expect(status.Phase).To(Equal(clusterpoolv1alpha1.ClusterClaimReady))
				g.Expect(status.SecretName).To(Equal("lab-kagent-w01-s011-cluster"))
				g.Expect(meta.IsStatusConditionTrue(status.Conditions, "Ready")).To(BeTrue())
			}, pollTimeout, pollInterval).Should(Succeed())
			Eventually(func() []claimEvent {
				return claimEvents(claim)
			}, pollTimeout, pollInterval).Should(ContainElement(
				claimEvent{Type: corev1.EventTypeNormal, Reason: "Ready", ClusterPod: pod.Name}))
		})
	})

	Describe("its events", func() {
		It("records Bound and Ready once each when claims bind warm pods, however soon each is reconciled again", func() {
			const claims = 4
			pool := newPool("once", claims, claims)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			for _, pod := range eventuallyClusterPods(pool, claims) {
				markReady(&pod)
			}

			// Binding a pod changes the pod, which reconciles its claim
			// again at once, while the claim's new status may not have
			// reached the operator's cache yet.
			var made []*clusterpoolv1alpha1.ClusterClaim
			for i := range claims {
				claim := newClaim(fmt.Sprintf("lab-kagent-w01-s1%02d", i), pool.Name)
				Expect(k8sClient.Create(ctx, claim)).To(Succeed())
				made = append(made, claim)
			}
			for _, claim := range made {
				eventuallyClaimSecret(claim)
			}

			Consistently(func(g Gomega) {
				for _, claim := range made {
					g.Expect(claimEventCount(claim, "Bound")).To(Equal(1), "Bound events on %s", claim.Name)
					g.Expect(claimEventCount(claim, "Ready")).To(Equal(1), "Ready events on %s", claim.Name)
				}
			}, 3*time.Second, pollInterval).Should(Succeed())
		})
	})

	Describe("a restarted operator", func() {
		It("keeps every binding, read from the cluster pods, and mints nothing again for a Ready claim", func() {
			pool := newPool("restarted", 2, 3)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			pods := eventuallyClusterPods(pool, 2)
			markReady(&pods[0])

			ready := newClaim("lab-kagent-w01-s014", pool.Name)
			Expect(k8sClient.Create(ctx, ready)).To(Succeed())
			Expect(eventuallyBoundClusterPod(ready).Name).To(Equal(pods[0].Name))
			secret := eventuallyClaimSecret(ready)

			// The second claim binds a starting pod: the pool's other first
			// pod, or the replacement the first binding started, whichever
			// is nearer to ready. Both may be created in the same second,
			// the resolution of a creation time.
			starting := newClaim("lab-kagent-w01-s015", pool.Name)
			Expect(k8sClient.Create(ctx, starting)).To(Succeed())
			startingPod := eventuallyBoundClusterPod(starting)
			Expect(startingPod.Name).NotTo(Equal(pods[0].Name))
			eventuallyClusterPods(pool, 3)

			// The operator stops, and the claims' statuses are lost with it:
			// only the cluster pods' labels still record the bindings.
			stopManager()
			for _, claim := range []*clusterpoolv1alpha1.ClusterClaim{ready, starting} {
				live := getClaim(Default, claim)
				live.Status = clusterpoolv1alpha1.ClusterClaimStatus{}
				Expect(k8sClient.Status().Update(ctx, live)).To(Succeed())
			}
			stopManager = startManager()

			Eventually(func(g Gomega) {
				status := getClaim(g, ready).Status
				g.Expect(status.Phase).To(Equal(clusterpoolv1alpha1.ClusterClaimReady))
				g.Expect(status.ClusterPod).To(Equal(pods[0].Name))
				g.Expect(status.SecretName).To(Equal(secret.Name))
				status = getClaim(g, starting).Status
				g.Expect(status.Phase).To(Equal(clusterpoolv1alpha1.ClusterClaimBound))
				g.Expect(status.ClusterPod).To(Equal(startingPod.Name))
			}, pollTimeout, pollInterval).Should(Succeed())
			Consistently(func(g Gomega) {
				g.Expect(boundClusterPods(ready)).To(ConsistOf(HaveField("Name", pods[0].Name)))
				g.Expect(boundClusterPods(starting)).To(ConsistOf(HaveField("Name", startingPod.Name)))
				same := &corev1.Secret{}
				g.Expect(k8sClient.Get(ctx, clientKey(secret), same)).To(Succeed())
				g.Expect(same.UID).To(Equal(secret.UID))
				g.Expect(same.ResourceVersion).To(Equal(secret.ResourceVersion))
				g.Expect(same.Data).To(Equal(secret.Data))
			}, 2*time.Second, pollInterval).Should(Succeed())
			consistentlyClusterPods(pool, 3)

			// The claim still starting gets its Secret once its pod is ready.
			markReady(startingPod)
			eventuallyClaimSecret(starting)
		})
	})

	Describe("racing", func() {
		It("binds one of two claims racing for the one unclaimed pod of a pool at its maximum, and leaves the other waiting with PoolFull", func() {
			pool := newPool("raced", 1, 1)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			only := eventuallyClusterPods(pool, 1)[0]
			markReady(&only)

			claims := []*clusterpoolv1alpha1.ClusterClaim{
				newClaim("lab-kagent-w01-s007", pool.Name),
				newClaim("lab-kagent-w01-s008", pool.Name),
			}
			var created sync.WaitGroup
			for _, claim := range claims {
				created.Go(func() {
					defer GinkgoRecover()
					Expect(k8sClient.Create(ctx, claim)).To(Succeed())
				})
			}
			created.Wait()

			var winner, loser *clusterpoolv1alpha1.ClusterClaim
			Eventually(func(g Gomega) {
				winner, loser = nil, nil
				for _, claim := range claims {
					switch status := getClaim(g, claim).Status; {
					case status.ClusterPod == only.Name:
						winner = claim
					case meta.FindStatusCondition(status.Conditions, "Bound") != nil &&
						meta.FindStatusCondition(status.Conditions, "Bound").Reason == "PoolFull":
						loser = claim
					}
				}
				g.Expect(winner).NotTo(BeNil(), "a claim is bound to the pool's pod")
				g.Expect(loser).NotTo(BeNil(), "a claim waits with PoolFull")
			}, pollTimeout, pollInterval).Should(Succeed())

			// The pod is ready, so the winner gets its Secret, and the loser,
			// which never held the pod, none.
			eventuallyClaimSecret(winner)
			Consistently(func(g Gomega) {
				g.Expect(boundClusterPods(winner)).To(ConsistOf(HaveField("Name", only.Name)))
				g.Expect(boundClusterPods(loser)).To(BeEmpty())
				g.Expect(getClaim(g, loser).Status.Phase).To(Equal(clusterpoolv1alpha1.ClusterClaimPending))
				g.Expect(k8sClient.Get(ctx, claimSecretKey(loser), &corev1.Secret{})).To(Satisfy(apierrors.IsNotFound))
			}, 2*time.Second, pollInterval).Should(Succeed())
			consistentlyClusterPods(pool, 1)
		})
	})

	Describe("waiting", func() {
		It("stays Pending with PoolFull while its pool is at its maximum with no unclaimed pod, and binds once a pod frees", func() {
			pool := newPool("full", 1, 1)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			eventuallyClusterPods(pool, 1)

			first := newClaim("lab-kagent-w01-s004", pool.Name)
			Expect(k8sClient.Create(ctx, first)).To(Succeed())
			taken := eventuallyBoundClusterPod(first)

			waiting := newClaim("lab-kagent-w01-s005", pool.Name)
			Expect(k8sClient.Create(ctx, waiting)).To(Succeed())

			Eventually(func(g Gomega) {
				status := getClaim(g, waiting).Status
				g.Expect(status.Phase).To(Equal(clusterpoolv1alpha1.ClusterClaimPending))
				g.Expect(status.ClusterPod).To(BeEmpty())
				g.Expect(meta.FindStatusCondition(status.Conditions, "Bound")).To(SatisfyAll(
					HaveField("Status", metav1.ConditionFalse),
					HaveField("Reason", "PoolFull"),
				))
			}, pollTimeout, pollInterval).Should(Succeed())
			Eventually(func() []claimEvent {
				return claimEvents(waiting)
			}, pollTimeout, pollInterval).Should(ContainElement(
				claimEvent{Type: corev1.EventTypeWarning, Reason: "PoolFull"}))
			Consistently(func() []corev1.Pod {
				return boundClusterPods(waiting)
			}, 2*time.Second, pollInterval).Should(BeEmpty())
			consistentlyClusterPods(pool, 1)

			// The first claim goes, as at a session's end, and its release
			// deletes its cluster pod.
			Expect(k8sClient.Delete(ctx, first)).To(Succeed())

			pod := eventuallyBoundClusterPod(waiting)
			Expect(pod.Name).NotTo(Equal(taken.Name))
			Eventually(func(g Gomega) {
				status := getClaim(g, waiting).Status
				g.Expect(status.ClusterPod).To(Equal(pod.Name))
				g.Expect(meta.FindStatusCondition(status.Conditions, "Bound")).To(SatisfyAll(
					HaveField("Status", metav1.ConditionTrue),
					HaveField("Reason", "Bound"),
				))
			}, pollTimeout, pollInterval).Should(Succeed())
			Eventually(func() []claimEvent {
				return claimEvents(waiting)
			}, pollTimeout, pollInterval).Should(ContainElement(
				claimEvent{Type: corev1.EventTypeNormal, Reason: "Bound", ClusterPod: pod.Name}))
		})

		It("stays Pending with PoolFull while a released cluster pod fills its pool's maximum, and binds a new one once that pod is gone", func() {
			pool := newPool("releasing", 0, 1)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())
			first := newClaim("lab-kagent-w01-s021", pool.Name)
			Expect(k8sClient.Create(ctx, first)).To(Succeed())
			released := eventuallyBoundClusterPod(first)

			// The first session ends, and its claim's release deletes its
			// cluster pod, which something holds as the kubelet does while
			// the pod's containers stop.
			hold(released)
			DeferCleanup(unhold, released)
			Expect(k8sClient.Delete(ctx, first)).To(Succeed())
			Eventually(func(g Gomega) {
				live := &corev1.Pod{}
				g.Expect(k8sClient.Get(ctx, clientKey(released), live)).To(Succeed())
				g.Expect(live.DeletionTimestamp).NotTo(BeNil())
			}, pollTimeout, pollInterval).Should(Succeed())

			waiting := newClaim("lab-kagent-w01-s022", pool.Name)
			Expect(k8sClient.Create(ctx, waiting)).To(Succeed())

			Eventually(func(g Gomega) {
				g.Expect(meta.FindStatusCondition(getClaim(g, waiting).Status.Conditions, "Bound")).To(
					HaveField("Reason", "PoolFull"))
			}, pollTimeout, pollInterval).Should(Succeed())
			Consistently(func() []string {
				return podNames(clusterPodsOf(pool))
			}, 2*time.Second, pollInterval).Should(Equal([]string{released.Name}),
				"no pod starts while the released one fills the maximum")

			unhold(released)
			pod := eventuallyBoundClusterPod(waiting)
			Expect(pod.Name).NotTo(Equal(released.Name))
			consistentlyClusterPods(pool, 1)
		})

		It("stays Pending with PoolNotFound while its pool does not exist, and binds once it does", func() {
			claim := newClaim("lab-kagent-w01-s006", "late")
			Expect(k8sClient.Create(ctx, claim)).To(Succeed())

			Eventually(func(g Gomega) {
				status := getClaim(g, claim).Status
				g.Expect(status.Phase).To(Equal(clusterpoolv1alpha1.ClusterClaimPending))
				g.Expect(meta.FindStatusCondition(status.Conditions, "Authorized")).To(SatisfyAll(
					HaveField("Status", metav1.ConditionFalse),
					HaveField("Reason", "PoolNotFound"),
				))
			}, pollTimeout, pollInterval).Should(Succeed())
			Eventually(func() []claimEvent {
				return claimEvents(claim)
			}, pollTimeout, pollInterval).Should(ContainElement(
				claimEvent{Type: corev1.EventTypeWarning, Reason: "PoolNotFound"}))

			pool := newPool("late", 0, 1)
			Expect(k8sClient.Create(ctx, pool)).To(Succeed())

			pod := eventuallyBoundClusterPod(claim)
			Expect(isControlledBy(pod, pool.UID)).To(BeTrue())
			Eventually(func(g Gomega) {
				g.Expect(getClaim(g, claim).Status.ClusterPod).To(Equal(pod.Name))
			}, pollTimeout, pollInterval).Should(Succeed())
		})
	})
})

// claimEvent is an event on a claim, with the cluster pod it names.
type claimEvent struct {
	Type, Reason, ClusterPod string
}

// claimEvents lists the events on a claim.
func claimEvents(claim *clusterpoolv1alpha1.ClusterClaim) []claimEvent {
	GinkgoHelper()

	list := &eventsv1.EventList{}
	Expect(k8sClient.List(ctx, list, client.InNamespace(claim.Namespace))).To(Succeed())
	var events []claimEvent
	for _, event := range list.Items {
		if event.Regarding.UID != claim.UID {
			continue
		}
		var related string
		if event.Related != nil && event.Related.Kind == "Pod" {
			related = event.Related.Name
		}
		events = append(events, claimEvent{Type: event.Type, Reason: event.Reason, ClusterPod: related})
	}
	return events
}

// claimEventCount counts the events of a reason on a claim, each repeat of
// an event in a series included.
func claimEventCount(claim *clusterpoolv1alpha1.ClusterClaim, reason string) int {
	GinkgoHelper()

	list := &eventsv1.EventList{}
	Expect(k8sClient.List(ctx, list, client.InNamespace(claim.Namespace))).To(Succeed())
	count := 0
	for _, event := range list.Items {
		if event.Regarding.UID != claim.UID || event.Reason != reason {
			continue
		}
		if event.Series != nil {
			count += int(event.Series.Count)
		} else {
			count++
		}
	}
	return count
}

// workshopNamespace stands in for a workshop namespace, where a session's
// claim is made.
const workshopNamespace = "lab-kagent-w01"

// newClaim returns a claim on a pool, in the workshop namespace, as a live
// session makes it: it makes the session's WorkshopSession, of the workshop
// namespace's WorkshopEnvironment, which Educates makes before a session's
// objects.
func newClaim(name, pool string) *clusterpoolv1alpha1.ClusterClaim {
	GinkgoHelper()

	ensureLiveSession(workshopNamespace, name)
	return claimIn(workshopNamespace, name, pool)
}

// getClaim re-reads a claim.
func getClaim(g Gomega, claim *clusterpoolv1alpha1.ClusterClaim) *clusterpoolv1alpha1.ClusterClaim {
	live := &clusterpoolv1alpha1.ClusterClaim{}
	g.Expect(k8sClient.Get(ctx, clientKey(claim), live)).To(Succeed())
	return live
}

// boundClusterPods lists the cluster pods whose labels bind them to a claim.
func boundClusterPods(claim *clusterpoolv1alpha1.ClusterClaim) []corev1.Pod {
	GinkgoHelper()

	pods := &corev1.PodList{}
	Expect(k8sClient.List(ctx, pods, client.InNamespace(clusterPodNamespace), client.MatchingLabels{
		clusterpoolv1alpha1.LabelClaimUID: string(claim.UID),
	})).To(Succeed())
	return pods.Items
}

// eventuallyBoundClusterPod waits until one cluster pod is bound to a claim,
// and returns it.
func eventuallyBoundClusterPod(claim *clusterpoolv1alpha1.ClusterClaim) *corev1.Pod {
	GinkgoHelper()

	var pods []corev1.Pod
	Eventually(func() []corev1.Pod {
		pods = boundClusterPods(claim)
		return pods
	}, pollTimeout, pollInterval).Should(HaveLen(1))
	return &pods[0]
}

// networkPolicyOf reads a cluster pod's NetworkPolicy, of its name.
func networkPolicyOf(g Gomega, pod *corev1.Pod) *networkingv1.NetworkPolicy {
	policy := &networkingv1.NetworkPolicy{}
	g.Expect(k8sClient.Get(ctx, clientKey(pod), policy)).To(Succeed())
	return policy
}

// containerPorts are the cluster pod's container ports by name, which a
// policy may name a port by.
var containerPorts = map[string]int32{"docker": 2376, "kube-apiserver": 6443}

// admits reports whether a NetworkPolicy admits a TCP connection to a port
// of the pods it polices, from a pod with the given labels in the given
// namespace, as a network plugin enforcing it would. A namespace selector
// sees a namespace's name in the label kubernetes.io/metadata.name, which
// the API server sets on every namespace.
func admits(policy *networkingv1.NetworkPolicy, namespace string, podLabels map[string]string, port int32) bool {
	GinkgoHelper()

	if !slices.Contains(policy.Spec.PolicyTypes, networkingv1.PolicyTypeIngress) {
		return true
	}
	namespaceLabels := labels.Set{"kubernetes.io/metadata.name": namespace}
	for _, rule := range policy.Spec.Ingress {
		if !admitsPort(rule.Ports, port) {
			continue
		}
		if len(rule.From) == 0 {
			return true
		}
		for _, peer := range rule.From {
			if peer.IPBlock != nil {
				continue
			}
			inNamespace := namespace == policy.Namespace
			if peer.NamespaceSelector != nil {
				inNamespace = selectorMatches(peer.NamespaceSelector, namespaceLabels)
			}
			podMatches := peer.PodSelector == nil || selectorMatches(peer.PodSelector, labels.Set(podLabels))
			if inNamespace && podMatches {
				return true
			}
		}
	}
	return false
}

// admitsPort reports whether a rule's ports admit a TCP port.
func admitsPort(ports []networkingv1.NetworkPolicyPort, port int32) bool {
	if len(ports) == 0 {
		return true
	}
	for _, p := range ports {
		if p.Protocol != nil && *p.Protocol != corev1.ProtocolTCP {
			continue
		}
		switch {
		case p.Port == nil:
			return true
		case p.Port.Type == intstr.String && containerPorts[p.Port.StrVal] == port:
			return true
		case p.Port.Type == intstr.Int && p.Port.IntVal <= port && port <= ptr.Deref(p.EndPort, p.Port.IntVal):
			return true
		}
	}
	return false
}

// selectorMatches reports whether a label selector matches labels.
func selectorMatches(selector *metav1.LabelSelector, set labels.Set) bool {
	GinkgoHelper()

	parsed, err := metav1.LabelSelectorAsSelector(selector)
	Expect(err).NotTo(HaveOccurred())
	return parsed.Matches(set)
}

// claimSecretKey is the key of a claim's Secret, which takes the claim's
// name.
func claimSecretKey(claim *clusterpoolv1alpha1.ClusterClaim) types.NamespacedName {
	return types.NamespacedName{Namespace: claim.Namespace, Name: claim.Name + "-cluster"}
}

// eventuallyClaimSecret waits until a claim's Secret exists, and returns
// it.
func eventuallyClaimSecret(claim *clusterpoolv1alpha1.ClusterClaim) *corev1.Secret {
	GinkgoHelper()

	secret := &corev1.Secret{}
	Eventually(func() error {
		return k8sClient.Get(ctx, claimSecretKey(claim), secret)
	}, pollTimeout, pollInterval).Should(Succeed())
	return secret
}

// verifiedClientCertificate checks that a PEM certificate and key are a
// pair, and that the certificate is for a client and signed by a CA, and
// returns the certificate.
func verifiedClientCertificate(certPEM, keyPEM []byte, ca *x509.Certificate) *x509.Certificate {
	GinkgoHelper()

	_, err := tls.X509KeyPair(certPEM, keyPEM)
	Expect(err).NotTo(HaveOccurred(), "the key is the certificate's")
	cert := parseCertificate(certPEM)
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	_, err = cert.Verify(x509.VerifyOptions{
		Roots:     roots,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	})
	Expect(err).NotTo(HaveOccurred(), "the certificate is a client's, signed by the CA")
	return cert
}
