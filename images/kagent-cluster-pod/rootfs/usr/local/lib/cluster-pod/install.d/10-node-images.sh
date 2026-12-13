# Imports the preloaded images into the kind node's containerd, for the
# host's platform, so that the kubelet finds every image kagent, Agent
# Substrate and kmcp run present. Their layers are dropped from containerd's
# content store once unpacked, which halves what they take of the pod's
# emptyDir; ctr does that only when it imports itself, with --local.
# cluster-pod sources this step in a subshell.

node="$CLUSTER_NAME-control-plane"
platform=$(docker version --format '{{.Server.Os}}/{{.Server.Arch}}')

docker exec --interactive "$node" \
    ctr --namespace k8s.io images import --local --platform "$platform" --discard-unpacked-layers - \
    < "$PRELOAD_DIR/node-images.tar" > /dev/null

# The kubelet looks an image pinned by tag and digest up by its digest alone,
# as <repository>@<digest>, and build.sh saved it by its tag: name it by its
# digest too.
missing=0
while IFS= read -r ref; do
    case "$ref" in
        *@sha256:*)
            name=${ref%@*}
            digest=${ref#*@}
            repository=$name
            case "${name##*/}" in *:*) repository=${name%:*} ;; esac
            lookup="$repository@$digest"
            docker exec "$node" ctr --namespace k8s.io images tag --force "$name" "$lookup" > /dev/null
            ;;
        *)
            lookup=$ref
            ;;
    esac
    if ! docker exec "$node" crictl inspecti "$lookup" > /dev/null 2>&1; then
        log "The kind node doesn't find the preloaded image $lookup." >&2
        missing=1
    fi
done < <(sed -e 's/#.*//' -e 's/[[:space:]]*$//' -e '/^$/d' "$PRELOAD_DIR/node-images.txt")
if [ "$missing" = 1 ]; then
    exit 1
fi
log "The kind node finds every preloaded image."
