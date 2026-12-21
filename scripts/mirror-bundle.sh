#!/usr/bin/env bash
#
# mirror-bundle.sh — package a release for installs without Internet access.
#
# Usage: scripts/mirror-bundle.sh <dist-dir> <version> [public-key]
#
# Writes popsink-mirror_<version>_terraform.zip and
# popsink-mirror_<version>_opentofu.zip into <dist-dir>. Each unzips to a
# directory usable as it is as a filesystem_mirror, or served over HTTPS as a
# network_mirror. They only differ by the registry host in the path. The
# checksums, their signature and the public key are next to the archives.
#
# The names do not start with terraform-provider- and are not in SHA256SUMS: the
# registries would take them for one more platform.
set -euo pipefail

dist="$(cd "${1:?dist directory}" && pwd)"
version="${2:?version, without the leading v}"
key="$(cd "$(dirname "$0")/.." && pwd)/popsink-release.asc"
name="terraform-provider-popsink_${version}"
sums="${dist}/${name}_SHA256SUMS"
[ -f "${sums}" ] || { echo "no ${sums}" >&2; exit 1; }

work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT

for client in terraform:registry.terraform.io opentofu:registry.opentofu.org; do
  bundle="popsink-mirror_${version}_${client%%:*}"
  dir="${work}/${bundle}/${client#*:}/popsink/popsink"
  mkdir -p "${dir}"

  archives='{}'
  while read -r sum file; do
    case "${file}" in
      "${name}"_*_*.zip) ;;
      *) continue ;;
    esac
    ln "${dist}/${file}" "${dir}/${file}" 2>/dev/null || cp "${dist}/${file}" "${dir}/${file}"
    platform="${file#"${name}_"}"
    archives="$(jq --arg p "${platform%.zip}" --arg url "${file}" --arg hash "zh:${sum}" \
      '.[$p] = {url: $url, hashes: [$hash]}' <<<"${archives}")"
  done <"${sums}"
  [ "${archives}" != '{}' ] || { echo "${sums} lists no provider archive" >&2; exit 1; }

  # The network mirror protocol's two documents.
  jq --arg v "${version}" -n '{versions: {($v): {}}}' >"${dir}/index.json"
  jq '{archives: .}' <<<"${archives}" >"${dir}/${version}.json"
  cp "${sums}" "${key}" "${dir}/"
  # Absent from an unsigned snapshot only; the release workflow requires it.
  if [ -f "${sums}.sig" ]; then cp "${sums}.sig" "${dir}/"; fi

  rm -f "${dist}/${bundle}.zip"
  # Stored: the archives inside are compressed already.
  (cd "${work}" && zip -q -0 -r "${dist}/${bundle}.zip" "${bundle}")
  echo "${dist}/${bundle}.zip"
done
