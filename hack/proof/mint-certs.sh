#!/usr/bin/env bash

# Mints what one cluster pod and the session bound to it need, as the
# operator will: two CAs of the pod's own, one for Docker's TLS and one the
# kind cluster takes as its own; Docker's server certificate, naming the
# pod's Service; and the two client certificates a session is given, Docker's
# and a cluster-admin one for the kind cluster. They go into
# .certs/<cluster pod>/, which Git ignores, the keys readable by their owner
# alone. Mints nothing when that directory is complete.
#
#   mint-certs.sh <cluster pod>

set -euo pipefail
. "$(dirname "$0")/lib.sh"

[ $# = 1 ] || die "Usage: mint-certs.sh <cluster pod>"
pod=$1
dir=$CERTS_ROOT/$pod
dns=$(service_dns_name "$pod")
days=30

if [ -f "$dir/admin-cert.pem" ]; then
    log "The certificates of $pod are minted already, in $dir."
    exit 0
fi

umask 077
rm -rf "$dir"
mkdir -p "$dir"
cd "$dir"

key() {
    openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 -out "$1" 2> /dev/null
}

# ca <name> <subject>
ca() {
    key "$1-key.pem"
    openssl req -x509 -new -key "$1-key.pem" -subj "$2" -days "$days" -sha256 \
        -addext "basicConstraints=critical,CA:TRUE" \
        -addext "keyUsage=critical,keyCertSign,cRLSign,digitalSignature" \
        -out "$1-cert.pem"
}

# leaf <name> <ca name> <subject> <extensions>
leaf() {
    key "$1-key.pem"
    openssl req -new -key "$1-key.pem" -subj "$3" \
        | openssl x509 -req -CA "$2-cert.pem" -CAkey "$2-key.pem" \
            -set_serial "0x$(openssl rand -hex 16)" -days "$days" -sha256 \
            -extfile <(printf '%s\n' "$4") -out "$1-cert.pem" 2> /dev/null
}

client_extensions='basicConstraints=critical,CA:FALSE
keyUsage=critical,digitalSignature,keyEncipherment
extendedKeyUsage=clientAuth'

ca docker-ca "/CN=$pod Docker CA"
leaf docker-server docker-ca "/CN=$dns" "basicConstraints=critical,CA:FALSE
keyUsage=critical,digitalSignature,keyEncipherment
extendedKeyUsage=serverAuth
subjectAltName=DNS:$dns,DNS:$pod.$NAMESPACE.svc,DNS:$pod.$NAMESPACE,DNS:$pod,DNS:localhost,IP:127.0.0.1"
leaf docker-client docker-ca "/CN=docker-client" "$client_extensions"

# kubeadm binds the group kubeadm:cluster-admins to cluster-admin.
ca kind-ca "/CN=$pod kind CA"
leaf admin kind-ca "/O=kubeadm:cluster-admins/CN=cluster-pool-admin" "$client_extensions"

log "Minted the certificates of $pod into $dir."
