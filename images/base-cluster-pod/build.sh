#!/bin/bash

# Builds the base cluster pod image for the host's platform, and pushes it to
# the registry of the Educates local cluster, or by its digest alone for a
# manifest list made from several builds, each on a host of its platform.
#
# The images the pod preloads, listed in preload/docker-images.txt, are
# pulled with Docker for each platform built and saved into
# preload/<os>-<arch>/docker-images.tar, which Git ignores, once, or again
# when their list changes. docker save keeps an image's index, and with it
# the digest a reference pins, while holding only the platform pulled.
#
#   IMAGE             the image to build, by default
#                     localhost:5001/cluster-pool/base-cluster-pod:latest;
#                     with PUSH=digest, its repository alone, with no tag
#   TARGET_PLATFORMS  the platforms to build for, separated by commas, by
#                     default the Docker server's alone; name more, such as
#                     linux/amd64,linux/arm64, only to build for them all
#   BUILDER           the buildx builder, by default the current Docker
#                     context's, which builds into Docker's own image store;
#                     PUSH=digest needs one of the docker-container driver,
#                     as docker buildx create makes
#   PUSH              1, the default, to push the image once built; 0 to
#                     build it without pushing; digest to push it to the
#                     repository by its digest alone, with no tag, and write
#                     that digest to DIGEST_FILE
#   DIGEST_FILE       with PUSH=digest, the file the pushed image's digest is
#                     written to

set -euo pipefail

cd "$(dirname "$0")"

IMAGE=${IMAGE:-localhost:5001/cluster-pool/base-cluster-pod:latest}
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

# The references the list $1 names, without its comments and blank lines.
references() {
    sed -e 's/#.*//' -e 's/[[:space:]]*$//' -e '/^$/d' "$1"
}

# Pulls the images of preload/docker-images.txt for platform $1 and saves
# them into preload/<os>-<arch>/docker-images.tar, unless the archive is
# newer than the list.
preload() {
    local list=preload/docker-images.txt platform=$1
    local archive=preload/${platform//\//-}/docker-images.tar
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
    preload "$platform"
done

if [ "$PUSH" = digest ]; then
    metadata=$(mktemp)
    trap 'rm -f "$metadata"' EXIT
    docker buildx build --builder "$BUILDER" --platform "$TARGET_PLATFORMS" \
        --output "type=image,name=$IMAGE,push-by-digest=true,name-canonical=true,push=true" \
        --metadata-file "$metadata" .
    digest=$(jq -r '."containerimage.digest"' "$metadata")
    [ -n "$digest" ] && [ "$digest" != null ] || { echo "ERROR: the build reported no digest." >&2; exit 1; }
    echo "Pushed $IMAGE@$digest."
    echo "$digest" > "$DIGEST_FILE"
    exit 0
fi

docker buildx build --builder "$BUILDER" --platform "$TARGET_PLATFORMS" --tag "$IMAGE" --load .

if [ "$PUSH" = 1 ]; then
    docker push "$IMAGE"
fi
