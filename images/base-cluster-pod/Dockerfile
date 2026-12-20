# syntax=docker/dockerfile:1

# A base cluster pod image: Docker, listening with TLS, and a kind cluster
# in it of one Kubernetes version, whose API server presents a certificate
# signed by the CA the pod is given, made from that version's kind node
# image, preloaded. It installs nothing. Images for a kind of cluster build
# on it. build.sh builds it for a version kubernetes-versions.txt lists,
# given in the build arguments below. See README.md and
# docs/cluster-pod-image-contract.md.

ARG DOCKER_VERSION=29.9.0

FROM docker:${DOCKER_VERSION}-dind

ARG TARGETOS
ARG TARGETARCH
ARG KIND_VERSION=v0.33.0

RUN apk add --no-cache bash coreutils curl jq openssl util-linux yq-go

# kind creates the cluster.
RUN cd /usr/local/bin \
    && curl -fsSL -o kind \
        "https://github.com/kubernetes-sigs/kind/releases/download/${KIND_VERSION}/kind-${TARGETOS}-${TARGETARCH}" \
    && echo "$(curl -fsSL "https://github.com/kubernetes-sigs/kind/releases/download/${KIND_VERSION}/kind-${TARGETOS}-${TARGETARCH}.sha256sum" | cut -d' ' -f1)  kind" \
        | sha256sum -c - \
    && chmod +x kind

COPY rootfs/ /

# The install hooks' directory, empty: the base image installs nothing.
RUN mkdir -p /usr/local/lib/cluster-pod/install.d

# The kind cluster's kubeconfig, for kubectl in the pod.
ENV KUBECONFIG=/run/cluster-pod/kubeconfig

# The Kubernetes version the image is for, as kubernetes-versions.txt lists
# it: the version, as 1.37, which names its preloaded archive; its full
# version, as v1.37.0; its kind node image, by its tag and digest; and the
# version of its kubectl. build.sh gives them all.
ARG KUBERNETES_VERSION
ARG KUBERNETES_FULL_VERSION
ARG KIND_NODE_IMAGE
ARG KUBECTL_VERSION

# kubectl, of the cluster's version, is how an install hook reaches it.
RUN : "${KUBERNETES_VERSION:?build.sh gives it}" "${KUBERNETES_FULL_VERSION:?build.sh gives it}" \
        "${KIND_NODE_IMAGE:?build.sh gives it}" "${KUBECTL_VERSION:?build.sh gives it}" \
    && cd /usr/local/bin \
    && curl -fsSL -o kubectl \
        "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/${TARGETOS}/${TARGETARCH}/kubectl" \
    && echo "$(curl -fsSL "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/${TARGETOS}/${TARGETARCH}/kubectl.sha256")  kubectl" \
        | sha256sum -c - \
    && chmod +x kubectl

COPY preload/${KUBERNETES_VERSION}/${TARGETOS}-${TARGETARCH}/kind-node-image.tar /opt/cluster-pod/preload/docker/base-cluster-pod.tar

# The kind node image the entrypoint creates the cluster from, unless a pool
# sets another: the one preloaded, by its tag. docker save keeps the
# manifest of the platform it saves, not the index the digest names, so the
# loaded image answers to its tag alone, and kind, given the digest, would
# pull the index again.
ENV CLUSTER_POD_KIND_NODE_IMAGE=${KIND_NODE_IMAGE%@*}

LABEL dev.educates.cluster-pod.kubernetes-version=${KUBERNETES_FULL_VERSION} \
      dev.educates.cluster-pod.kind-node-image=${KIND_NODE_IMAGE}

# docker-init, the image's tini, reaps what the cluster pod's scripts leave.
ENTRYPOINT ["docker-init", "--", "/usr/local/bin/cluster-pod"]
