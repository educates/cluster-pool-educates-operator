# cluster-pool Educates operator
#
# There is no kustomize tree: controller-gen writes the CRDs and the
# operator's RBAC straight into the Helm chart, the only install path.

SHELL := /usr/bin/env bash
.SHELLFLAGS := -eu -o pipefail -c
.DEFAULT_GOAL := help

# The operator image for local work, pushed to the local cluster's
# registry. GitHub Actions publish the operator image to GHCR, naming their
# own (.github/workflows/release.yaml).
IMG ?= localhost:5001/cluster-pool/operator:latest
CONTAINER_TOOL ?= docker

# Platforms of a multiarch image, as linux/amd64,linux/arm64. Empty unless
# given: images build for the host's platform alone.
TARGET_PLATFORMS ?=

CHART_DIR ?= charts/cluster-pool-educates-operator
CRD_OUTPUT_DIR ?= $(CHART_DIR)/crds
RBAC_OUTPUT_DIR ?= $(CHART_DIR)/templates/rbac
# The ClusterRole controller-gen generates from the +kubebuilder:rbac
# markers, and the Role it generates from those that name the cluster pods'
# namespace, which the chart binds to the operator's ServiceAccount.
RBAC_ROLE_NAME ?= cluster-pool-educates-operator-manager
# The cluster pods' namespace the markers name, the chart's default.
CLUSTER_POD_NAMESPACE ?= cluster-pool-pods

LOCALBIN ?= $(shell pwd)/bin
CONTROLLER_GEN ?= $(LOCALBIN)/controller-gen
ENVTEST ?= $(LOCALBIN)/setup-envtest
GOLANGCI_LINT ?= $(LOCALBIN)/golangci-lint

## Tool versions
CONTROLLER_TOOLS_VERSION ?= v0.23.0
GOLANGCI_LINT_VERSION ?= v2.16.0

# gomodver resolves a dependency's version from go.mod, honouring any
# replace directive, so the envtest versions follow the dependencies.
define gomodver
$(shell go list -m -f '{{if .Replace}}{{.Replace.Version}}{{else}}{{.Version}}{{end}}' $(1) 2>/dev/null)
endef

ENVTEST_VERSION ?= $(shell v='$(call gomodver,sigs.k8s.io/controller-runtime)'; \
  [ -n "$$v" ] || { echo "Set ENVTEST_VERSION manually (controller-runtime replace has no tag)" >&2; exit 1; }; \
  printf '%s\n' "$$v" | sed -E 's/^v?([0-9]+)\.([0-9]+).*/release-\1.\2/')

ENVTEST_K8S_VERSION ?= $(shell v='$(call gomodver,k8s.io/api)'; \
  [ -n "$$v" ] || { echo "Set ENVTEST_K8S_VERSION manually (k8s.io/api replace has no tag)" >&2; exit 1; }; \
  printf '%s\n' "$$v" | sed -E 's/^v?[0-9]+\.([0-9]+).*/1.\1/')

##@ General

.PHONY: help
help: ## Display this help.
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m\n"} /^[a-zA-Z_0-9-]+:.*?##/ { printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2 } /^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) }' $(MAKEFILE_LIST)

##@ Development

.PHONY: manifests
manifests: controller-gen ## Generate the CRDs and RBAC into the Helm chart.
	@mkdir -p "$(CRD_OUTPUT_DIR)" "$(RBAC_OUTPUT_DIR)"
	"$(CONTROLLER_GEN)" \
		crd paths="./..." output:crd:artifacts:config="$(CRD_OUTPUT_DIR)" \
		rbac:roleName=$(RBAC_ROLE_NAME) output:rbac:artifacts:config="$(RBAC_OUTPUT_DIR)"
	@# The markers' grants in the cluster pods' namespace name its default,
	@# and controller-gen writes them into a Role there. The chart names the
	@# namespace from its value instead.
	sed -e 's|^  namespace: $(CLUSTER_POD_NAMESPACE)$$|  namespace: {{ include "cluster-pool-educates-operator.clusterPodNamespace" . }}|' \
		"$(RBAC_OUTPUT_DIR)/role.yaml" > "$(RBAC_OUTPUT_DIR)/role.yaml.tmp"
	mv "$(RBAC_OUTPUT_DIR)/role.yaml.tmp" "$(RBAC_OUTPUT_DIR)/role.yaml"
	@! grep -n '^  namespace: [a-z]' "$(RBAC_OUTPUT_DIR)/role.yaml" || { \
		echo "ERROR: a generated Role names a namespace other than the cluster pods'." >&2; exit 1; }

.PHONY: generate
generate: controller-gen ## Generate the DeepCopy implementations.
	"$(CONTROLLER_GEN)" object paths="./..."

.PHONY: fmt
fmt: ## Run go fmt.
	go fmt ./...

.PHONY: vet
vet: ## Run go vet.
	go vet ./...

.PHONY: lint
lint: golangci-lint ## Run golangci-lint.
	"$(GOLANGCI_LINT)" run

.PHONY: chart-lint
chart-lint: ## Lint the chart and render it with its defaults.
	helm lint --strict "$(CHART_DIR)"
	helm template cluster-pool "$(CHART_DIR)" --namespace cluster-pool-system > /dev/null

.PHONY: test
test: manifests generate fmt vet setup-envtest ## Run the envtest suite, without the end-to-end suite.
	KUBEBUILDER_ASSETS="$(shell "$(ENVTEST)" use $(ENVTEST_K8S_VERSION) --bin-dir "$(LOCALBIN)" -p path)" \
		go test $$(go list ./... | grep -v /test/e2e) -coverprofile cover.out

.PHONY: build
build: manifests generate fmt vet ## Build the manager binary.
	go build -o bin/manager ./cmd

.PHONY: run
run: manifests generate fmt vet ## Run the operator against the current kubeconfig, without leader election.
	go run ./cmd --cluster-pod-namespace=$(CLUSTER_POD_NAMESPACE)

##@ Educates

# Educates' WorkshopEnvironment and WorkshopSession CRDs, which the operator
# reads to admit a claim. The envtest suite serves them in place of
# Educates. They come from the Educates commit EDUCATES_REF, the one the
# test cluster runs: refresh them when that moves, and not otherwise.
EDUCATES_REPOSITORY ?= educates/educates-training-platform
EDUCATES_REF ?= 1db98c3a1bcf30600dbaab5a598db3669444ec59
EDUCATES_CRD_SOURCE_DIR ?= installer/charts/educates-training-platform/charts/session-manager/crds
EDUCATES_CRD_KINDS ?= workshopenvironment workshopsession
EDUCATES_CRD_DIR ?= internal/controller/testdata/crds/educates

.PHONY: vendor-educates-crds
vendor-educates-crds: ## Re-pull Educates' WorkshopEnvironment and WorkshopSession CRDs from EDUCATES_REF.
	@tmp="$$(mktemp -d)"; \
	trap 'rm -rf "$$tmp"' EXIT; \
	for kind in $(EDUCATES_CRD_KINDS); do \
		path="$(EDUCATES_CRD_SOURCE_DIR)/$$kind.yaml"; \
		url="https://raw.githubusercontent.com/$(EDUCATES_REPOSITORY)/$(EDUCATES_REF)/$$path"; \
		curl -sSLf -o "$$tmp/$$kind.yaml" "$$url" \
			|| { echo "ERROR: could not fetch $$url" >&2; exit 1; }; \
		{ \
			printf '%s\n' "# Vendored from $(EDUCATES_REPOSITORY)@$(EDUCATES_REF):$$path"; \
			printf '%s\n' '# by `make vendor-educates-crds`: change EDUCATES_REF there, not this file.'; \
			cat "$$tmp/$$kind.yaml"; \
		} > "$(EDUCATES_CRD_DIR)/$$kind.yaml"; \
	done; \
	echo "Refreshed $(EDUCATES_CRD_DIR) from $(EDUCATES_REPOSITORY)@$(EDUCATES_REF): review the diff before committing."

##@ End-to-end

# The end-to-end suite runs on a kind cluster of its own, whose kubeconfig
# is a file of its own: nothing here reads or writes the default kubeconfig
# or changes its current context.
E2E_CLUSTER ?= cluster-pool-e2e
E2E_KUBECONFIG ?= $(LOCALBIN)/e2e/kubeconfig
# The Kubernetes version of the base cluster pod image the suite runs, as
# 1.37, one images/base-cluster-pod/kubernetes-versions.txt lists: by
# default the newest it lists. The e2e kind cluster, where the operator
# runs, is kind's default whatever the version.
E2E_KUBERNETES_VERSION ?= $(shell images/base-cluster-pod/kubernetes-versions.sh newest version)
# The images the suite runs, built for the host's platform and loaded into
# the kind cluster by kind, never pushed.
E2E_OPERATOR_IMG ?= cluster-pool/operator:e2e
E2E_CLUSTER_POD_IMG ?= cluster-pool/$(shell images/base-cluster-pod/kubernetes-versions.sh "$(E2E_KUBERNETES_VERSION)" image_name):e2e
# 1 keeps the kind cluster once make e2e ends, passed or failed, for a look
# or for make test-e2e to run the suite again. Otherwise make e2e deletes it.
E2E_KEEP_CLUSTER ?= 0

.PHONY: e2e
e2e: ## Create the e2e kind cluster, load the images, install Educates' two CRDs and the chart, run the suite, and delete the cluster unless E2E_KEEP_CLUSTER=1.
	@status=0; \
	$(MAKE) e2e-cluster e2e-images e2e-deploy test-e2e || status=$$?; \
	if [ "$(E2E_KEEP_CLUSTER)" = 1 ]; then \
		echo "Kept the kind cluster $(E2E_CLUSTER), whose kubeconfig is $(E2E_KUBECONFIG); make e2e-cluster-delete deletes it."; \
	else \
		$(MAKE) e2e-cluster-delete; \
	fi; \
	exit $$status

.PHONY: e2e-cluster
e2e-cluster: ## Create the e2e kind cluster, unless it exists, and write its kubeconfig.
	@[ -n "$(E2E_KUBECONFIG)" ] || { echo "ERROR: E2E_KUBECONFIG names no file." >&2; exit 1; }
	@mkdir -p "$(dir $(E2E_KUBECONFIG))"
	@# kind's own network plugin, kindnetd, enforces NetworkPolicies with the
	@# kube-network-policies controller it embeds, so the cluster needs no
	@# other plugin for the suite's check of a pod without the session's label.
	@if kind get clusters 2> /dev/null | grep -qx "$(E2E_CLUSTER)"; then \
		echo "The kind cluster $(E2E_CLUSTER) exists."; \
		kind export kubeconfig --name "$(E2E_CLUSTER)" --kubeconfig "$(E2E_KUBECONFIG)"; \
	else \
		kind create cluster --name "$(E2E_CLUSTER)" --kubeconfig "$(E2E_KUBECONFIG)" --wait 2m; \
	fi

.PHONY: e2e-images
e2e-images: ## Build the operator image and the base cluster pod image of E2E_KUBERNETES_VERSION for the host's platform and load them into the e2e cluster.
	@[ -n "$(E2E_KUBERNETES_VERSION)" ] || { echo "ERROR: E2E_KUBERNETES_VERSION names no Kubernetes version." >&2; exit 1; }
	$(MAKE) docker-build IMG="$(E2E_OPERATOR_IMG)"
	KUBERNETES_VERSION="$(E2E_KUBERNETES_VERSION)" IMAGE="$(E2E_CLUSTER_POD_IMG)" PUSH=0 images/base-cluster-pod/build.sh
	kind load docker-image --name "$(E2E_CLUSTER)" "$(E2E_OPERATOR_IMG)" "$(E2E_CLUSTER_POD_IMG)"

.PHONY: e2e-deploy
e2e-deploy: ## Install Educates' two CRDs and the chart, with the loaded operator image, in the e2e cluster.
	@[ -n "$(E2E_KUBECONFIG)" ] || { echo "ERROR: E2E_KUBECONFIG names no file." >&2; exit 1; }
	@# Educates' WorkshopEnvironment and WorkshopSession CRDs, not Educates:
	@# the suite makes the objects Educates would. The operator reads them,
	@# so they go first.
	kubectl --kubeconfig "$(E2E_KUBECONFIG)" apply --server-side \
		$(foreach kind,$(EDUCATES_CRD_KINDS),--filename "$(EDUCATES_CRD_DIR)/$(kind).yaml")
	kubectl --kubeconfig "$(E2E_KUBECONFIG)" wait --for=condition=Established --timeout=1m \
		$(foreach kind,$(EDUCATES_CRD_KINDS),crd/$(kind)s.training.educates.dev)
	helm upgrade --install cluster-pool "$(CHART_DIR)" --kubeconfig "$(E2E_KUBECONFIG)" \
		--namespace cluster-pool-system --create-namespace \
		--set image.repository="$(firstword $(subst :, ,$(E2E_OPERATOR_IMG)))" \
		--set image.tag="$(lastword $(subst :, ,$(E2E_OPERATOR_IMG)))" \
		--set image.pullPolicy=Never \
		--wait --timeout 5m
	@# The image's tag stays the same when it is built and loaded again, so
	@# the operator is restarted to run the one loaded last.
	kubectl --kubeconfig "$(E2E_KUBECONFIG)" --namespace cluster-pool-system \
		rollout restart deployment --selector app.kubernetes.io/instance=cluster-pool
	kubectl --kubeconfig "$(E2E_KUBECONFIG)" --namespace cluster-pool-system \
		rollout status deployment --selector app.kubernetes.io/instance=cluster-pool --timeout 2m

.PHONY: e2e-cluster-delete
e2e-cluster-delete: ## Delete the e2e kind cluster and its kubeconfig.
	@[ -n "$(E2E_KUBECONFIG)" ] || { echo "ERROR: E2E_KUBECONFIG names no file." >&2; exit 1; }
	kind delete cluster --name "$(E2E_CLUSTER)" --kubeconfig "$(E2E_KUBECONFIG)"
	rm -f "$(E2E_KUBECONFIG)"

.PHONY: test-e2e
test-e2e: ## Run the end-to-end suite on the e2e cluster, which make e2e stands up.
	E2E_KUBECONFIG="$(E2E_KUBECONFIG)" E2E_CLUSTER_POD_IMAGE="$(E2E_CLUSTER_POD_IMG)" \
		E2E_KUBERNETES_VERSION="$(E2E_KUBERNETES_VERSION)" \
		go test ./test/e2e/... -count=1 -timeout 30m -v -ginkgo.v

##@ Build

.PHONY: docker-build
docker-build: ## Build the operator image for the host's platform.
	$(CONTAINER_TOOL) build -t $(IMG) .

.PHONY: docker-push
docker-push: ## Push the operator image.
	$(CONTAINER_TOOL) push $(IMG)

.PHONY: docker-buildx
docker-buildx: ## Build and push a multiarch operator image for TARGET_PLATFORMS.
	@# A manifest list cannot be loaded into the local daemon, so this builds
	@# and pushes in one step. The Dockerfile's builder stage runs on the
	@# build platform and cross-compiles, so no architecture runs under QEMU.
	@[ -n "$(TARGET_PLATFORMS)" ] || { \
		echo "ERROR: set TARGET_PLATFORMS, as TARGET_PLATFORMS=linux/amd64,linux/arm64." >&2; \
		echo "       make docker-build builds for the host's platform." >&2; \
		exit 1; \
	}
	$(CONTAINER_TOOL) buildx build --platform "$(TARGET_PLATFORMS)" -t $(IMG) --push .

##@ CI

# no-drift fails, showing the difference, when the paths $(1) differ from
# what is committed, new files included: what make $(2) wrote must be
# committed.
define no-drift
@test -z "$$(git status --porcelain -- $(1))" || { \
	git status --short -- $(1); git diff -- $(1); \
	echo "ERROR: make $(2) changed files. Run it and commit what it writes." >&2; exit 1; }
endef

.PHONY: ci
ci: ## Everything CI runs, in one step so local and CI cannot drift.
	$(MAKE) manifests
	$(call no-drift,$(CRD_OUTPUT_DIR) $(RBAC_OUTPUT_DIR),manifests)
	$(MAKE) generate
	$(call no-drift,api,generate)
	$(MAKE) fmt
	$(call no-drift,'*.go',fmt)
	$(MAKE) vet
	go build ./...
	$(MAKE) test
	$(MAKE) lint
	$(MAKE) chart-lint

##@ Tools

$(LOCALBIN):
	mkdir -p $(LOCALBIN)

.PHONY: controller-gen
controller-gen: $(CONTROLLER_GEN) ## Install controller-gen.
$(CONTROLLER_GEN): $(LOCALBIN)
	$(call go-install-tool,$(CONTROLLER_GEN),sigs.k8s.io/controller-tools/cmd/controller-gen,$(CONTROLLER_TOOLS_VERSION))

.PHONY: setup-envtest
setup-envtest: $(ENVTEST) ## Install setup-envtest and the API server binaries.
	@"$(ENVTEST)" use $(ENVTEST_K8S_VERSION) --bin-dir "$(LOCALBIN)" -p path >/dev/null
$(ENVTEST): $(LOCALBIN)
	$(call go-install-tool,$(ENVTEST),sigs.k8s.io/controller-runtime/tools/setup-envtest,$(ENVTEST_VERSION))

.PHONY: golangci-lint
golangci-lint: $(GOLANGCI_LINT) ## Install golangci-lint.
$(GOLANGCI_LINT): $(LOCALBIN)
	$(call go-install-tool,$(GOLANGCI_LINT),github.com/golangci/golangci-lint/v2/cmd/golangci-lint,$(GOLANGCI_LINT_VERSION))

# go-install-tool installs a tool into bin/ under a version-suffixed name and
# links it, so a version bump reinstalls and an unchanged version does not.
define go-install-tool
@[ -f "$(1)-$(3)" ] && [ "$$(readlink -- "$(1)" 2>/dev/null)" = "$(1)-$(3)" ] || { \
set -e; \
package=$(2)@$(3) ;\
echo "Downloading $${package}" ;\
rm -f "$(1)" ;\
GOBIN="$(LOCALBIN)" go install $${package} ;\
mv "$(LOCALBIN)/$$(basename "$(1)")" "$(1)-$(3)" ;\
} ;\
ln -sf "$$(realpath "$(1)-$(3)")" "$(1)"
endef
