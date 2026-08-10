#!/bin/sh
set -eu

source_dir="${LETSENCRYPT_LIVE_DIR:-/etc/letsencrypt/live/panel.umitylmz.com}"
target_dir="${PROXY_TLS_DIR:-/etc/nginx/tls}"
fullchain_source="${source_dir}/fullchain.pem"
privkey_source="${source_dir}/privkey.pem"

for source_file in "$fullchain_source" "$privkey_source"; do
    if [ ! -r "$source_file" ]; then
        echo "Required TLS source is not readable: $source_file" >&2
        exit 66
    fi
done

mkdir -p "$target_dir"
umask 077
fullchain_tmp="${target_dir}/.fullchain.pem.$$"
privkey_tmp="${target_dir}/.privkey.pem.$$"
cert_pub_tmp="${target_dir}/.cert-pub.$$"
key_pub_tmp="${target_dir}/.key-pub.$$"

cleanup() {
    rm -f "$fullchain_tmp" "$privkey_tmp" "$cert_pub_tmp" "$key_pub_tmp"
}
trap cleanup EXIT HUP INT TERM

cp "$fullchain_source" "$fullchain_tmp"
cp "$privkey_source" "$privkey_tmp"

openssl x509 -in "$fullchain_tmp" -noout >/dev/null
openssl pkey -in "$privkey_tmp" -noout >/dev/null
openssl x509 -in "$fullchain_tmp" -pubkey -noout >"$cert_pub_tmp"
openssl pkey -in "$privkey_tmp" -pubout >"$key_pub_tmp"
if ! cmp -s "$cert_pub_tmp" "$key_pub_tmp"; then
    echo "TLS certificate and private key do not match" >&2
    exit 65
fi

chmod 0440 "$fullchain_tmp" "$privkey_tmp"
chown 101:65534 "$fullchain_tmp" "$privkey_tmp"
mv -f "$fullchain_tmp" "${target_dir}/fullchain.pem"
mv -f "$privkey_tmp" "${target_dir}/privkey.pem"

echo "Proxy TLS certificate material synchronized."
