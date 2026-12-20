#!/bin/bash

# Reads kubernetes-versions.txt, beside it, the Kubernetes versions a base
# cluster pod image is built for, for build.sh, the Makefile, the by-hand
# harness, and the release and end-to-end workflows.
#
#   kubernetes-versions.sh                   the versions the file lists, as
#                                            1.37, one a line, newest last
#   kubernetes-versions.sh <version>         that version's settings, one
#                                            <name>=<value> a line
#   kubernetes-versions.sh <version> <name>  that version's setting <name>,
#                                            its value alone
#
# <version> is a version the file lists, or newest, the newest it lists.
# Its settings:
#
#   version          the version, as 1.37
#   full_version     the Kubernetes version of its kind node image, as
#                    v1.37.0
#   image_name       the name of its base cluster pod image, as
#                    base-cluster-pod-kubernetes-1-37, with no registry
#   kind_node_image  its kind node image, by its tag and digest
#   kubectl_version  the version of the kubectl its image carries
#
# It fails, naming the line, when a line of the file isn't a version, a
# kind node image of that version by its tag and digest, and a kubectl of
# that version; naming the versions the file lists, when <version> isn't
# one of them; and naming the settings, when <name> isn't one of them.

set -euo pipefail

file=$(cd "$(dirname "$0")" && pwd)/kubernetes-versions.txt
version_pattern='^[0-9]+\.[0-9]+$'

die() {
    printf 'ERROR: %s\n' "$*" >&2
    exit 1
}

# Whether $1 is a patch release of the version $2, as v1.37.4 is of 1.37.
is_patch_of() {
    local patch=${1#v"$2".}
    [ "$patch" != "$1" ] && [ -n "$patch" ] && [ -z "${patch//[0-9]/}" ]
}

# The file's lines, as "<version> <node image> <kubectl version>", without
# its comments and blank lines, each checked.
lines() {
    local number=0 line version image kubectl rest name digest seen=' '
    while IFS= read -r line || [ -n "$line" ]; do
        number=$((number + 1))
        line=${line%%#*}
        version= image= kubectl= rest=
        read -r version image kubectl rest <<< "$line"
        [ -n "$version" ] || continue
        local where="${file##*/}:$number"
        [[ $version =~ $version_pattern ]] \
            || die "$where: $version isn't a Kubernetes version, as 1.37."
        [ -n "$kubectl" ] && [ -z "$rest" ] \
            || die "$where: a line is a version, its kind node image and its kubectl version."
        case $seen in
            *" $version "*) die "$where: $version is listed twice." ;;
        esac
        seen="$seen$version "
        name=${image%@sha256:*}
        digest=${image#"$name"@sha256:}
        [ "$name" != "$image" ] && [ ${#digest} = 64 ] && [ -z "${digest//[0-9a-f]/}" ] \
            || die "$where: $image doesn't name its digest, as <image>:<tag>@sha256:<digest>."
        is_patch_of "${name##*:}" "$version" \
            || die "$where: $image isn't a kind node image of Kubernetes $version by its tag, as :v$version.0."
        is_patch_of "$kubectl" "$version" \
            || die "$where: $kubectl isn't a kubectl version of Kubernetes $version, as v$version.0."
        printf '%s %s %s\n' "$version" "$image" "$kubectl"
    done < "$file"
}

# The whole file is read and checked before anything is printed.
all=$(lines)
[ -n "$all" ] || die "${file##*/} lists no Kubernetes version."
versions=$(cut -d' ' -f1 <<< "$all" | sort -t. -k1,1n -k2,2n)

case $# in
    0)
        printf '%s\n' "$versions"
        ;;
    1 | 2)
        wanted=$1
        if [ "$wanted" = newest ]; then
            wanted=${versions##*$'\n'}
        fi
        # The version's line, its version compared as text, so that neither
        # 1.370 nor 01.37 is 1.37.
        line=
        if [[ $wanted =~ $version_pattern ]]; then
            while read -r version image kubectl; do
                if [ "$version" = "$wanted" ]; then
                    line="$version $image $kubectl"
                fi
            done <<< "$all"
        fi
        [ -n "$line" ] \
            || die "${file##*/} lists no Kubernetes version $1, only $(paste -sd, - <<< "$versions" | sed 's/,/, /g')."
        read -r version image kubectl <<< "$line"
        name=${image%@sha256:*}
        settings="version=$version
full_version=${name##*:}
image_name=base-cluster-pod-kubernetes-${version//./-}
kind_node_image=$image
kubectl_version=$kubectl"
        if [ $# = 1 ]; then
            printf '%s\n' "$settings"
            exit 0
        fi
        while IFS== read -r name value; do
            if [ "$name" = "$2" ]; then
                printf '%s\n' "$value"
                exit 0
            fi
        done <<< "$settings"
        die "$2 isn't a setting, only $(cut -d= -f1 <<< "$settings" | paste -sd, - | sed 's/,/, /g')."
        ;;
    *)
        echo "Usage: $0 [<version> [<name>]]" >&2
        exit 2
        ;;
esac
