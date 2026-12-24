#!/bin/sh
# Writes the signing certificate to the file $1 with Apple's root certificate
# added to its chain. Reads it, base64, from MACOS_SIGN_P12, and its password
# from MACOS_SIGN_PASSWORD, which stays the same.
#
# A .p12 exported from Keychain Access lacks the root. The signer in GoReleaser
# then makes a signature that Apple notarizes but macOS refuses to run
# (https://github.com/anchore/quill/issues/945).
set -eu
umask 077
root=$(dirname "$0")/apple-root-ca.crt
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

printf %s "$MACOS_SIGN_P12" | base64 -d > "$work/in.p12"
# -legacy reads the older encryption that Keychain Access uses.
openssl pkcs12 -legacy -in "$work/in.p12" -passin env:MACOS_SIGN_PASSWORD -nodes -out "$work/chain.pem" 2> "$work/log" ||
	{ echo "The signing certificate could not be read" >&2; exit 1; }

# The last full line of a certificate is part of its signature, so it is unique.
if ! grep -qxF "$(tail -n 3 "$root" | head -n 1)" "$work/chain.pem"; then
	cat "$root" >> "$work/chain.pem"
	echo "Added Apple's root certificate to the chain"
fi
openssl pkcs12 -legacy -export -in "$work/chain.pem" -passout env:MACOS_SIGN_PASSWORD \
	-certpbe PBE-SHA1-3DES -keypbe PBE-SHA1-3DES -macalg sha1 -out "$1"
