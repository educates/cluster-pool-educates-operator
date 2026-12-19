#!/bin/bash

# Builds the base cluster pod image of a Kubernetes version that
# kubernetes-versions.txt lists, for the host's platform, and pushes it to
# the registry of the Educates local cluster, or by its digest alone for a
# manifest list made from several builds, each on a host of its platform.
#
# The version's kind node image is pulled with Docker for each platform
# built, by the digest the versions file pins, and saved by its tag into
# preload/<version>/<os>-<arch>/kind-node-image.tar, which Git ignores,
# once, or again when the versions file is newer. docker save --platform
# holds only the platform pulled, its manifest in place of the index the
# digest names, so the image the cluster pod loads answers to its tag.
#
#   KUBERNETES_VERSION  the Kubernetes version to build, as 1.37, one the
#                       versions file lists, by default the newest it lists
#   IMAGE               the image to build, by default
#                       localhost:5001/cluster-pool/base-cluster-pod-kubernetes-<major>-<minor>:latest;
#                       with PUSH=digest, its repository alone, with no tag
#   TARGET_PLATFORMS    the platforms to build for, separated by commas, by
#                       default the Docker server's alone; name more, such as
#                       linux/amd64,linux/arm64, only to build for them all
#   BUILDER             the buildx builder, by default the current Docker
#                       context's, which builds into Docker's own image
#                       store; PUSH=digest needs one of the docker-container
#                       driver, as docker buildx create makes
#   PUSH                1, the default, to push the image once built; 0 to
#                       build it without pushing; digest to push it to the
#                       repository by its digest alone, with no tag, and
#                       write that digest to DIGEST_FILE
#   DIGEST_FILE         with PUSH=digest, the file the pushed image's digest
#                       is written to

set -euo pipefail

cd "$(dirname "$0")"

VERSIONS_FILE=kubernetes-versions.txt

# The version's settings, which kubernetes-versions.sh reads from the
# versions file, failing, naming the versions it lists, for one it doesn't.
if [ -z "${KUBERNETES_VERSION:-}" ]; then
    versions=$(./kubernetes-versions.sh)
    KUBERNETES_VERSION=${versions##*$'\n'}
fi
settings=$(./kubernetes-versions.sh "$KUBERNETES_VERSION")
while IFS== read -r name value; do
    case "$name" in
        full_version) full_version=$value ;;
        kind_node_image) kind_node_image=$value ;;
        kubectl_version) kubectl_version=$value ;;
    esac
done <<< "$settings"

IMAGE=${IMAGE:-localhost:5001/cluster-pool/base-cluster-pod-kubernetes-${KUBERNETES_VERSION//./-}:latest}
TARGET_PLATFORMS=${TARGET_PLATFORMS:-$(docker version --format '{{.Server.Os}}/{{.Server.Arch}}')}
BUILDER=${BUILDER:-$(docker context show)}
PUSH=${PUSH:-1}

case "$PUSH" in
    0 | 1) ;;
    digest)
        [ -n "${DIGEST_FILE:-}" ] || { echo "ERROR: PUSH=digest needs DIGEST_FILE." >&2; exit 1; }
        case "${IMAGE##*/}" in
            *:*) echo "ERROR: with PUSH=digest, IMAGE names a repository, with no tag: $IMAGE" >&2; exit 1 ;;
        esac
        ;;
    *) echo "ERROR: PUSH is 1, 0 or digest, not $PUSH." >&2; exit 1 ;;
esac

# Pulls the version's kind node image for platform $1 and saves it into
# preload/<version>/<os>-<arch>/kind-node-image.tar, unless the archive is
# newer than the versions file.
preload() {
    local platform=$1
    local archive=preload/$KUBERNETES_VERSION/${platform//\//-}/kind-node-image.tar
    if [ -f "$archive" ] && [ "$archive" -nt "$VERSIONS_FILE" ]; then
        echo "$archive is up to date."
        return
    fi
    mkdir -p "$(dirname "$archive")"
    echo "Pulling $kind_node_image for $platform."
    docker pull --quiet --platform "$platform" "$kind_node_image" > /dev/null
    # Docker keeps an image pulled by tag and digest by its digest alone, and
    # saves it with no name: it is named by its tag.
    local name=${kind_node_image%@*}
    docker tag "${name%:*}@${kind_node_image#*@}" "$name"
    echo "Saving $name for $platform into $archive."
    docker save --platform "$platform" --output "$archive.partial" "$name"
    mv "$archive.partial" "$archive"
}

IFS=, read -r -a platforms <<< "$TARGET_PLATFORMS"
for platform in "${platforms[@]}"; do
    preload "$platform"
done

build_args=(
    --build-arg "KUBERNETES_VERSION=$KUBERNETES_VERSION"
    --build-arg "KUBERNETES_FULL_VERSION=$full_version"
    --build-arg "KIND_NODE_IMAGE=$kind_node_image"
    --build-arg "KUBECTL_VERSION=$kubectl_version"
)
echo "Building $IMAGE, of Kubernetes $full_version, for $TARGET_PLATFORMS."

if [ "$PUSH" = digest ]; then
    metadata=$(mktemp)
    trap 'rm -f "$metadata"' EXIT
    docker buildx build --builder "$BUILDER" --platform "$TARGET_PLATFORMS" "${build_args[@]}" \
        --output "type=image,name=$IMAGE,push-by-digest=true,name-canonical=true,push=true" \
        --metadata-file "$metadata" .
    digest=$(jq -r '."containerimage.digest"' "$metadata")
    [ -n "$digest" ] && [ "$digest" != null ] || { echo "ERROR: the build reported no digest." >&2; exit 1; }
    echo "Pushed $IMAGE@$digest."
    echo "$digest" > "$DIGEST_FILE"
    exit 0
fi

docker buildx build --builder "$BUILDER" --platform "$TARGET_PLATFORMS" "${build_args[@]}" --tag "$IMAGE" --load .

if [ "$PUSH" = 1 ]; then
    docker push "$IMAGE"
fi
