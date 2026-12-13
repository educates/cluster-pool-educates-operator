#!/bin/bash

# Builds the kagent cluster pod image for the host's platform, and pushes it
# to the registry of the Educates local cluster.
#
# The images the pod preloads are pulled with Docker for the host's platform
# and saved into preload/*.tar, which Git ignores, once, or again when their
# list changes. docker save keeps an image's index, and with it the digest a
# chart pins, while holding only the platform pulled.
#
#   IMAGE     the image to build, by default
#             localhost:5001/cluster-pool/kagent-cluster-pod:draft
#   PLATFORM  the platform to build for, by default the Docker server's
#   BUILDER   the buildx builder, by default the current Docker context's,
#             which builds into Docker's own image store
#   PUSH      0 to build without pushing

set -euo pipefail

cd "$(dirname "$0")"

IMAGE=${IMAGE:-localhost:5001/cluster-pool/kagent-cluster-pod:draft}
PLATFORM=${PLATFORM:-$(docker version --format '{{.Server.Os}}/{{.Server.Arch}}')}
BUILDER=${BUILDER:-$(docker context show)}
PUSH=${PUSH:-1}

# The references a list names, without its comments and blank lines.
references() {
    sed -e 's/#.*//' -e 's/[[:space:]]*$//' -e '/^$/d' "$1"
}

# Pulls the images of preload/$1.txt and saves them into preload/$1.tar,
# unless the archive is newer than the list.
preload() {
    local list=preload/$1.txt archive=preload/$1.tar
    if [ -f "$archive" ] && [ "$archive" -nt "$list" ]; then
        echo "preload/$1.tar is up to date."
        return
    fi
    local ref name repository names=()
    while IFS= read -r ref; do
        echo "Pulling $ref for $PLATFORM."
        docker pull --quiet --platform "$PLATFORM" "$ref" > /dev/null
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
    echo "Saving ${#names[@]} images into $archive."
    docker save --output "$archive.partial" "${names[@]}"
    mv "$archive.partial" "$archive"
}

preload docker-images
preload node-images

docker buildx build --builder "$BUILDER" --platform "$PLATFORM" --tag "$IMAGE" --load .

if [ "$PUSH" = 1 ]; then
    docker push "$IMAGE"
fi
