# What the cluster pod images' build.sh share: pulling the images a cluster
# pod preloads. Sourced from an image's directory, never run.
#
# Each list preload/<list>.txt names images by reference, one a line, with
# comments after #. For each platform built, its images are pulled with
# Docker and saved into preload/<os>-<arch>/<list>.tar, which Git ignores,
# once, or again when the list changes. docker save keeps an image's index,
# and with it the digest a chart pins, while holding only the platform
# pulled.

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

# Pulls and saves the images of every list in preload/ for each platform
# of $1, separated by commas.
preload_all() {
    local platforms platform list
    IFS=, read -r -a platforms <<< "$1"
    for platform in "${platforms[@]}"; do
        for list in preload/*.txt; do
            preload "$(basename "$list" .txt)" "$platform"
        done
    done
}
