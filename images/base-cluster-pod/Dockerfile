# syntax=docker/dockerfile:1

# The base cluster pod image: Docker, listening with TLS, and a kind cluster
# in it whose API server presents a certificate signed by the CA the pod is
# given, made from a preloaded node image. It installs nothing. Images for a
# kind of cluster build on it. See README.md and
# docs/cluster-pod-image-contract.md.

ARG DOCKER_VERSION=29.9.0

FROM docker:${DOCKER_VERSION}-dind

ARG TARGETOS
ARG TARGETARCH
ARG KIND_VERSION=v0.33.0
ARG KUBECTL_VERSION=v1.35.12

RUN apk add --no-cache bash coreutils curl jq openssl util-linux yq-go

# kind creates the cluster, and kubectl is how an install hook reaches it.
RUN cd /usr/local/bin \
    && curl -fsSL -o kind \
        "https://github.com/kubernetes-sigs/kind/releases/download/${KIND_VERSION}/kind-${TARGETOS}-${TARGETARCH}" \
    && echo "$(curl -fsSL "https://github.com/kubernetes-sigs/kind/releases/download/${KIND_VERSION}/kind-${TARGETOS}-${TARGETARCH}.sha256sum" | cut -d' ' -f1)  kind" \
        | sha256sum -c - \
    && curl -fsSL -o kubectl \
        "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/${TARGETOS}/${TARGETARCH}/kubectl" \
    && echo "$(curl -fsSL "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/${TARGETOS}/${TARGETARCH}/kubectl.sha256")  kubectl" \
        | sha256sum -c - \
    && chmod +x kind kubectl

COPY preload/${TARGETOS}-${TARGETARCH}/docker-images.tar /opt/cluster-pod/preload/docker/base-cluster-pod.tar

COPY rootfs/ /

# The install hooks' directory, empty: the base image installs nothing.
RUN mkdir -p /usr/local/lib/cluster-pod/install.d

# The kind cluster's kubeconfig, for kubectl in the pod.
ENV KUBECONFIG=/run/cluster-pod/kubeconfig

# docker-init, the image's tini, reaps what the cluster pod's scripts leave.
ENTRYPOINT ["docker-init", "--", "/usr/local/bin/cluster-pod"]
