# syntax=docker/dockerfile:1

# The kagent cluster pod image: the base cluster pod image, its kind cluster
# created as the kagent labs create theirs, with kagent and Agent Substrate
# installed by its install hooks from the charts and images in it. See
# README.md and docs/cluster-pod-image-contract.md.

ARG BASE_IMAGE=localhost:5001/cluster-pool/base-cluster-pod:latest

FROM ${BASE_IMAGE}

ARG TARGETOS
ARG TARGETARCH
ARG HELM_VERSION=v4.3.3
ARG KAGENT_VERSION=v1.0.2
ARG KAGENT_CHART_VERSION=1.0.2
ARG SUBSTRATE_CHART_VERSION=1.0.0

# The kagent CLI installs kagent and Agent Substrate, and runs Helm to do it.
RUN cd /usr/local/bin \
    && curl -fsSL -o /tmp/helm.tar.gz \
        "https://get.helm.sh/helm-${HELM_VERSION}-${TARGETOS}-${TARGETARCH}.tar.gz" \
    && echo "$(curl -fsSL "https://get.helm.sh/helm-${HELM_VERSION}-${TARGETOS}-${TARGETARCH}.tar.gz.sha256sum" | cut -d' ' -f1)  /tmp/helm.tar.gz" \
        | sha256sum -c - \
    && tar -xzf /tmp/helm.tar.gz --strip-components 1 "${TARGETOS}-${TARGETARCH}/helm" \
    && rm /tmp/helm.tar.gz \
    && curl -fsSL -o kagent \
        "https://github.com/kagent-dev/kagent/releases/download/${KAGENT_VERSION}/kagent-${TARGETOS}-${TARGETARCH}" \
    && echo "$(curl -fsSL "https://github.com/kagent-dev/kagent/releases/download/${KAGENT_VERSION}/kagent-${TARGETOS}-${TARGETARCH}.sha256" | cut -d' ' -f1)  kagent" \
        | sha256sum -c - \
    && chmod +x helm kagent

# The charts kagent install installs, at the versions the kagent CLI names,
# unpacked into the directory the install hook names as their repository, so
# that the install fetches none.
RUN mkdir -p /opt/cluster-pod/charts \
    && for chart in kagent-crds kagent; do \
        helm pull "oci://ghcr.io/kagent-dev/kagent/helm/$chart" --version "$KAGENT_CHART_VERSION" \
            --untar --untardir /opt/cluster-pod/charts || exit 1; \
    done \
    && for chart in substrate-crds substrate substrate-atelet substrate-podcert; do \
        helm pull "oci://ghcr.io/kagent-dev/substrate/helm/$chart" --version "$SUBSTRATE_CHART_VERSION" \
            --untar --untardir /opt/cluster-pod/charts || exit 1; \
    done \
    && rm -rf /root/.cache/helm /root/.config/helm

# Images the kind cluster's pods run, which the install hook imports into the
# kind node's containerd, and their list, by which it checks that the node
# finds each.
COPY preload/${TARGETOS}-${TARGETARCH}/node-images.tar /opt/cluster-pod/preload/node/kagent-cluster-pod.tar
COPY preload/node-images.txt /opt/cluster-pod/preload/node/kagent-cluster-pod.txt

# Images the labs run or build from in the pod's Docker, which the base
# image's entrypoint loads with its own before it creates the cluster.
COPY preload/${TARGETOS}-${TARGETARCH}/docker-images.tar /opt/cluster-pod/preload/docker/kagent-cluster-pod.tar

# The kind configuration and the install hooks.
COPY rootfs/ /
