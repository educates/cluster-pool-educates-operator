#!/bin/bash

# Builds the base cluster pod image for the host's platform, and pushes it to
# the registry of the Educates local cluster.
#
# The images the pod preloads, listed in preload/docker-images.txt, are
# pulled with Docker for each platform built and saved into
# preload/<os>-<arch>/docker-images.tar, which Git ignores, once, or again
# when their list changes, as ../preload.sh does.
#
#   IMAGE             the image to build, by default
#                     localhost:5001/cluster-pool/base-cluster-pod:latest
#   TARGET_PLATFORMS  the platforms to build for, separated by commas, by
#                     default the Docker server's alone; name more, such as
#                     linux/amd64,linux/arm64, only to build for them all
#   BUILDER           the buildx builder, by default the current Docker
#                     context's, which builds into Docker's own image store
#   PUSH              0 to build without pushing

set -euo pipefail

cd "$(dirname "$0")"

IMAGE=${IMAGE:-localhost:5001/cluster-pool/base-cluster-pod:latest}
TARGET_PLATFORMS=${TARGET_PLATFORMS:-$(docker version --format '{{.Server.Os}}/{{.Server.Arch}}')}
BUILDER=${BUILDER:-$(docker context show)}
PUSH=${PUSH:-1}

. ../preload.sh
preload_all "$TARGET_PLATFORMS"

docker buildx build --builder "$BUILDER" --platform "$TARGET_PLATFORMS" --tag "$IMAGE" --load .

if [ "$PUSH" = 1 ]; then
    docker push "$IMAGE"
fi
