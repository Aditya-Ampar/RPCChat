
#!/usr/bin/env bash
set -euo pipefail

CERT_DIR="certs"
CERT_FILE="$CERT_DIR/server.crt"
KEY_FILE="$CERT_DIR/server.key"

echo "[*] Creating certificate directory..."
mkdir -p "$CERT_DIR"

if [[ -f "$CERT_FILE" && -f "$KEY_FILE" && "${1:-}" != "--force" ]]; then
    echo "[!] Certificate already exists."
    echo "[!] Run with --force to regenerate."
    exit 1
fi

umask 077

echo "[*] Generating self-signed TLS certificate..."

openssl req -x509 \
    -newkey rsa:2048 \
    -nodes \
    -keyout "$KEY_FILE" \
    -out "$CERT_FILE" \
    -days 365 \
    -subj "/C=IN/ST=Karnataka/L=Bengaluru/O=RPCChat/CN=localhost" \
    -addext "subjectAltName=DNS:localhost,IP:127.0.0.1" \
    -addext "keyUsage=critical,digitalSignature,keyEncipherment" \
    -addext "extendedKeyUsage=serverAuth" \
    -addext "basicConstraints=critical,CA:FALSE"

chmod 600 "$KEY_FILE"

echo "[✓] Certificate generated."
echo "    Certificate: $CERT_FILE"
echo "    Private key: $KEY_FILE"
echo ""
echo "[*] Certificate hostname verification:"
openssl x509 -in "$CERT_FILE" -noout -checkhost localhost
openssl x509 -in "$CERT_FILE" -noout -checkip 127.0.0.1

