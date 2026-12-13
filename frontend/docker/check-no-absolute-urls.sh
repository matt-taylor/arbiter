#!/bin/sh
# Fail if the built screen holds an absolute URL to a machine: http:// or
# https:// followed by a domostack.me, domostack.dev or home.arpa host, or a
# 192.168. address. Bare domain names (for example a list of valid domains)
# are allowed.
set -eu
dir="${1:?usage: check-no-absolute-urls.sh <dist dir>}"
pattern='https?://(([A-Za-z0-9-]+\.)*(domostack\.me|domostack\.dev|home\.arpa)|192\.168\.)'
if grep -rEnoI "$pattern" "$dir"; then
  echo "check-no-absolute-urls: absolute machine URL found in $dir (above)" >&2
  exit 1
fi
echo "check-no-absolute-urls: none in $dir"
