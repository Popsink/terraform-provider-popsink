#!/usr/bin/env bash
#
# test-mirror-bundle.sh — install the provider from a mirror bundle in a
# container that has no network, then plan against a data-plane stubbed inside it.
#
# Usage: scripts/test-mirror-bundle.sh <bundle.zip> <terraform|tofu> <image>
set -euo pipefail

bundle="${1:?bundle}"
cli="${2:?terraform or tofu}"
image="${3:?container image}"
version="$(basename "${bundle}" .zip | sed -E 's/^popsink-mirror_(.*)_[a-z]+$/\1/')"

work="$(mktemp -d "${TMPDIR:-/tmp}/popsink-mirror.XXXXXX")"
trap 'rm -rf "${work}"' EXIT
unzip -q "${bundle}" -d "${work}/unzipped"
mv "${work}"/unzipped/* "${work}/mirror"

cat >"${work}/cli.rc" <<'RC'
provider_installation {
  filesystem_mirror {
    path    = "/work/mirror"
    include = ["popsink/popsink"]
  }
  direct {
    exclude = ["popsink/popsink"]
  }
}
RC
cat >"${work}/main.tf" <<TF
terraform {
  required_providers {
    popsink = {
      source  = "popsink/popsink"
      version = "= ${version}"
    }
  }
}
provider "popsink" {
  base_url = "http://127.0.0.1:8080/api"
  token    = "test"
}
data "popsink_team" "data" { name = "data" }
output "team" { value = data.popsink_team.data.id }
TF
cat >"${work}/answer.sh" <<'SH'
#!/bin/sh
while read -r line && [ "${line}" != "$(printf '\r')" ]; do :; done
body='{"id":"team-from-the-stub","name":"data","description":"","env_id":"e"}'
printf 'HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nConnection: close\r\nContent-Length: %d\r\n\r\n%s' "${#body}" "${body}"
SH
cat >"${work}/run.sh" <<SH
set -eu
mkdir /tmp/ws && cp /work/main.tf /tmp/ws && cd /tmp/ws
nc -lk -s 127.0.0.1 -p 8080 -e sh /work/answer.sh &
export TF_CLI_CONFIG_FILE=/work/cli.rc
${cli} init -no-color -input=false
${cli} plan -no-color -input=false
SH

out="$(docker run --rm --network none -v "${work}:/work:ro" --entrypoint sh "${image}" /work/run.sh 2>&1)" \
  || { echo "${out}"; exit 1; }
echo "${out}"
grep -q "Installed popsink/popsink v${version}" <<<"${out}"
grep -q "team-from-the-stub" <<<"${out}"
echo "OK: ${cli} installed ${version} and planned without network"
