# syntax=docker/dockerfile:1

# A first draft of the kagent cluster pod image: Docker, listening with TLS
# and keeping its containers in the pod's cgroup, a kind cluster named
# session in it, with kagent and Agent Substrate installed from preloaded
# images, and a ready marker written last. See README.md.

ARG DOCKER_VERSION=29.9.0

FROM docker:${DOCKER_VERSION}-dind

ARG TARGETARCH
ARG KIND_VERSION=v0.33.0
ARG KUBECTL_VERSION=v1.35.12
ARG HELM_VERSION=v4.3.3
ARG KAGENT_VERSION=v1.0.2

RUN apk add --no-cache bash coreutils curl jq openssl util-linux

# kind creates the cluster; kubectl and Helm are what the kagent CLI runs to
# install kagent and Agent Substrate.
RUN curl -fsSL -o /usr/local/bin/kind \
        "https://github.com/kubernetes-sigs/kind/releases/download/${KIND_VERSION}/kind-linux-${TARGETARCH}" \
    && curl -fsSL -o /usr/local/bin/kubectl \
        "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/${TARGETARCH}/kubectl" \
    && curl -fsSL "https://get.helm.sh/helm-${HELM_VERSION}-linux-${TARGETARCH}.tar.gz" \
        | tar -xzf - -C /usr/local/bin --strip-components 1 "linux-${TARGETARCH}/helm" \
    && curl -fsSL -o /usr/local/bin/kagent \
        "https://github.com/kagent-dev/kagent/releases/download/${KAGENT_VERSION}/kagent-linux-${TARGETARCH}" \
    && chmod +x /usr/local/bin/kind /usr/local/bin/kubectl /usr/local/bin/kagent

COPY preload/docker-images.tar preload/node-images.tar /opt/cluster-pod/preload/
COPY preload/docker-images.txt preload/node-images.txt /opt/cluster-pod/preload/

COPY rootfs/ /

# The kind cluster's kubeconfig, for kubectl in the pod.
ENV KUBECONFIG=/run/cluster-pod/kubeconfig

# docker-init, the image's tini, reaps what the cluster pod's scripts leave.
ENTRYPOINT ["docker-init", "--", "/usr/local/bin/cluster-pod"]
