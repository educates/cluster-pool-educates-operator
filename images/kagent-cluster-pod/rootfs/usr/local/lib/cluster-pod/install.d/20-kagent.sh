# Installs kagent and Agent Substrate with the kagent CLI, as the labs'
# prepare-cluster.sh does, from the images 10-node-images.sh imported. The
# charts still come from ghcr.io. cluster-pod sources this step in a
# subshell. What the install takes, as environment variables:
#
#   KAGENT_PROVIDER       the default model provider, OpenAI by default
#   OPENAI_API_KEY        the provider's key, which the kagent CLI reads and
#                         keeps in kagent's Secret; the pod takes it from a
#                         Secret, never from the image
#   KAGENT_VALUES         values for kagent's chart, as YAML, such as the
#                         model and the gateway URL a Site's labs use
#   KAGENT_ATELET_VALUES  values for Substrate's node agent, as YAML; by
#                         default, A03's: skill images on localhost:5001 are
#                         pulled from the kind-registry container instead

default_atelet_values='atelet:
  extraArgs:
  - --localhost-registry-replacement=kind-registry:5000'

config_dir=$HOME/.config/kagent
mkdir -p "$config_dir"
printf '%s\n' "${KAGENT_VALUES:-}" > "$config_dir/values.yaml"
printf '%s\n' "${KAGENT_ATELET_VALUES:-$default_atelet_values}" > "$config_dir/atelet-values.yaml"
cat > "$config_dir/install.yaml" <<EOF
install:
  kagent:
    valuesFiles:
    - $config_dir/values.yaml
  atelet:
    valuesFiles:
    - $config_dir/atelet-values.yaml
EOF

kagent --config "$config_dir/install.yaml" install --provider "${KAGENT_PROVIDER:-OpenAI}"

# What the kubelet still pulled, which the preload missed.
pulled=$(kubectl get events --all-namespaces --field-selector reason=Pulling \
    --output jsonpath='{range .items[*]}{.message}{"\n"}{end}' | sort -u)
if [ -n "$pulled" ]; then
    log "The kubelet pulled what the preload missed:"
    printf '%s\n' "$pulled"
else
    log "The kubelet pulled no image."
fi
