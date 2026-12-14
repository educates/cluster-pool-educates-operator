#!/bin/bash

# Builds the kagent cluster pod image on the base cluster pod image for the
# host's platform, and pushes it to the registry of the Educates local
# cluster.
#
# The images the pod preloads are pulled with Docker for each platform built
# and saved, a list preload/<list>.txt into preload/<os>-<arch>/<list>.tar,
# which Git ignores, once, or again when the list changes. docker save keeps
# an image's index, and with it the digest a chart pins, while holding only
# the platform pulled.
#
#   IMAGE             the image to build, by default
#                     localhost:5001/cluster-pool/kagent-cluster-pod:latest
#   BASE_IMAGE        the base cluster pod image it builds on, by default
#                     localhost:5001/cluster-pool/base-cluster-pod:latest
#   TARGET_PLATFORMS  the platforms to build for, separated by commas, by
#                     default the Docker server's alone; name more, such as
#                     linux/amd64,linux/arm64, only to build for them all
#   BUILDER           the buildx builder, by default the current Docker
#                     context's, which builds into Docker's own image store
#   PUSH              0 to build without pushing

set -euo pipefail

cd "$(dirname "$0")"

IMAGE=${IMAGE:-localhost:5001/cluster-pool/kagent-cluster-pod:latest}
BASE_IMAGE=${BASE_IMAGE:-localhost:5001/cluster-pool/base-cluster-pod:latest}
TARGET_PLATFORMS=${TARGET_PLATFORMS:-$(docker version --format '{{.Server.Os}}/{{.Server.Arch}}')}
BUILDER=${BUILDER:-$(docker context show)}
PUSH=${PUSH:-1}

# The references a list names, without its comments and blank lines.
references() {
    sed -e 's/#.*//' -e 's/[[:space:]]*$//' -e '/^$/d' "$1"
}

# Pulls the images of preload/$1.txt for platform $2 and saves them into
# preload/<os>-<arch>/$1.tar, unless the archive is newer than the list.
preload() {
    local list=preload/$1.txt platform=$2
    local archive=preload/${platform//\//-}/$1.tar
    if [ -f "$archive" ] && [ "$archive" -nt "$list" ]; then
        echo "$archive is up to date."
        return
    fi
    mkdir -p "$(dirname "$archive")"
    local ref name repository names=()
    while IFS= read -r ref; do
        echo "Pulling $ref for $platform."
        docker pull --quiet --platform "$platform" "$ref" > /dev/null
        # Docker keeps an image pulled by tag and digest by its digest alone,
        # and saves it with no name: name it by its tag.
        case "$ref" in
            *@sha256:*)
                name=${ref%@*}
                repository=$name
                case "${name##*/}" in *:*) repository=${name%:*} ;; esac
                docker tag "$repository@${ref#*@}" "$name"
                ;;
            *)
                name=$ref
                ;;
        esac
        names+=("$name")
    done < <(references "$list")
    echo "Saving ${#names[@]} images for $platform into $archive."
    docker save --platform "$platform" --output "$archive.partial" "${names[@]}"
    mv "$archive.partial" "$archive"
}

IFS=, read -r -a platforms <<< "$TARGET_PLATFORMS"
for platform in "${platforms[@]}"; do
    for list in preload/*.txt; do
        preload "$(basename "$list" .txt)" "$platform"
    done
done

docker buildx build --builder "$BUILDER" --platform "$TARGET_PLATFORMS" \
    --build-arg BASE_IMAGE="$BASE_IMAGE" --tag "$IMAGE" --load .

if [ "$PUSH" = 1 ]; then
    docker push "$IMAGE"
fi
