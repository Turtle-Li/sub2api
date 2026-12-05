#!/usr/bin/env bash
set -euo pipefail

# Generate a self-signed private CA and paired mTLS certificates for
# Tokyo Core (sub2-core-tokyo) <-> Silicon Valley sub2-ext (sub2-ext-sv).
# Usage:
#   ./gen-mtls-certs.sh <output_dir> <tokyo_public_ip> <sv_public_ip> [days=3650]

if [[ $# -lt 3 ]]; then
  echo "Usage: $0 <output_dir> <tokyo_public_ip> <sv_public_ip> [days=3650]" >&2
  exit 1
fi

OUT_DIR="$1"
TOKYO_IP="$2"
SV_IP="$3"
DAYS="${4:-3650}"

umask 077
mkdir -p "$OUT_DIR"

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

# 1. Private CA (ECDSA P-256)
openssl ecparam -name prime256v1 -genkey -noout -out "$TMP_DIR/ca.key"
openssl req -x509 -new -key "$TMP_DIR/ca.key" -sha256 -days "$DAYS" \
  -subj "/CN=sub2api-mtls-ca" \
  -addext "basicConstraints=critical,CA:TRUE,pathlen:0" \
  -addext "keyUsage=critical,keyCertSign,cRLSign" \
  -out "$TMP_DIR/ca.crt"

issue_peer() {
  local name="$1"
  local cn="$2"
  local ip="$3"

  openssl ecparam -name prime256v1 -genkey -noout -out "$TMP_DIR/${name}.key"
  openssl req -new -key "$TMP_DIR/${name}.key" -subj "/CN=${cn}" -out "$TMP_DIR/${name}.csr"
  cat > "$TMP_DIR/${name}.ext" <<EOF
basicConstraints=CA:FALSE
keyUsage=critical,digitalSignature
extendedKeyUsage=serverAuth,clientAuth
subjectAltName=DNS:${cn},IP:${ip}
EOF
  openssl x509 -req -in "$TMP_DIR/${name}.csr" \
    -CA "$TMP_DIR/ca.crt" -CAkey "$TMP_DIR/ca.key" -CAcreateserial \
    -out "$TMP_DIR/${name}.crt" -days "$DAYS" -sha256 -extfile "$TMP_DIR/${name}.ext"
  cat "$TMP_DIR/${name}.crt" "$TMP_DIR/${name}.key" > "$TMP_DIR/${name}.pem"
}

issue_peer "tokyo" "sub2-core-tokyo" "$TOKYO_IP"
issue_peer "sv" "sub2-ext-sv" "$SV_IP"

install -m 0644 "$TMP_DIR/ca.crt" "$OUT_DIR/ca.crt"
install -m 0600 "$TMP_DIR/ca.key" "$OUT_DIR/ca.key"
install -m 0600 "$TMP_DIR/tokyo.pem" "$OUT_DIR/tokyo.pem"
install -m 0600 "$TMP_DIR/sv.pem" "$OUT_DIR/sv.pem"

echo "Generated mTLS CA and peer bundles in $OUT_DIR (valid ${DAYS} days):"
echo "  - ca.crt / ca.key (keep ca.key offline/safe; distribute only ca.crt)"
echo "  - tokyo.pem (CN=sub2-core-tokyo, IP=${TOKYO_IP})"
echo "  - sv.pem    (CN=sub2-ext-sv, IP=${SV_IP})"
