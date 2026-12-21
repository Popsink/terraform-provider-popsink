#!/usr/bin/env bash
#
# release.sh — first signed Terraform Registry release, step by step (DEV-1047).
#
# Usage:
#   scripts/release.sh keygen              # 1. generate the release GPG key
#   scripts/release.sh secrets <dir>       # 2. set GPG_PRIVATE_KEY / GPG_PASSPHRASE
#   scripts/release.sh tag <version>       # 3. tag main and wait for the release workflow
#   scripts/release.sh publish <version>   # 4. check the draft release and publish it
#   scripts/release.sh registry <dir>      # 5. register the provider on the registry (manual)
#   scripts/release.sh verify <version>    # 6. check the registry and `terraform init`
#   scripts/release.sh all <version>       # everything above, in order
#
# Every step that changes something outside this machine (secrets, tag push,
# release publication) asks for confirmation first. The key is generated in a
# throwaway GnuPG home, so it never lands in your personal keyring.
#
# Requires: gh (authenticated, admin on the repo), gpg, git, jq, curl.
# Optional: terraform (for the `terraform init` check).
# Compatible with macOS bash 3.2.

set -euo pipefail

REPO="Popsink/terraform-provider-popsink"
PROVIDER="popsink/popsink"
REGISTRY_API="https://registry.terraform.io/v1/providers/${PROVIDER}"
REQUIRED_PLATFORMS="linux_amd64 linux_arm64 darwin_amd64 darwin_arm64 windows_amd64"

# --- helpers -----------------------------------------------------------------

info() { printf '\033[1;34m==>\033[0m %s\n' "$*"; }
ok()   { printf '\033[1;32m ok\033[0m %s\n' "$*"; }
warn() { printf '\033[1;33m !!\033[0m %s\n' "$*" >&2; }
die()  { printf '\033[1;31mERR\033[0m %s\n' "$*" >&2; exit 1; }

confirm() {
  local answer
  printf '\033[1;33m??\033[0m %s [y/N] ' "$1"
  read -r answer
  case "${answer}" in y|Y|yes|YES|o|O|oui) return 0 ;; *) return 1 ;; esac
}

need() {
  local cmd
  for cmd in "$@"; do
    command -v "${cmd}" >/dev/null 2>&1 || die "'${cmd}' is required but not installed"
  done
}

check_version() {
  [[ "${1:-}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]] \
    || die "version must look like v0.0.1 (got '${1:-}')"
}

read_passphrase() {
  # Sets PASSPHRASE. Asks twice when $1 = confirm.
  local again
  printf 'GPG passphrase: '
  read -rs PASSPHRASE; echo
  [ -n "${PASSPHRASE}" ] || die "empty passphrase"
  if [ "${1:-}" = "confirm" ]; then
    printf 'Repeat passphrase: '
    read -rs again; echo
    [ "${PASSPHRASE}" = "${again}" ] || die "passphrases do not match"
  fi
}

TMP_GNUPGHOME=""
cleanup() {
  if [ -n "${TMP_GNUPGHOME}" ] && [ -d "${TMP_GNUPGHOME}" ]; then
    gpgconf --homedir "${TMP_GNUPGHOME}" --kill gpg-agent >/dev/null 2>&1 || true
    rm -rf "${TMP_GNUPGHOME}"
  fi
}
trap cleanup EXIT

new_gnupghome() {
  # Short path under /tmp: gpg-agent's socket lives in the home dir, and macOS
  # caps socket paths at ~104 chars ($TMPDIR is too long).
  TMP_GNUPGHOME="$(mktemp -d /tmp/prgpg.XXXXXX)"
  chmod 700 "${TMP_GNUPGHOME}"
}

g() { gpg --homedir "${TMP_GNUPGHOME}" --batch --quiet "$@"; }

# --- 1. keygen ---------------------------------------------------------------

cmd_keygen() {
  need gpg gpgconf
  local name="${RELEASE_KEY_NAME:-Popsink Release}"
  local email="${RELEASE_KEY_EMAIL:-}"
  if [ -z "${email}" ]; then
    printf 'Email for the key UID (team release address, not a personal one): '
    read -r email
  fi
  [ -n "${email}" ] || die "an email is required (or set RELEASE_KEY_EMAIL)"
  [[ "${email}" =~ ^[^@[:space:]]+@[^@[:space:]]+\.[A-Za-z]{2,}$ ]] \
    || die "'${email}' is not a complete email address (e.g. name@example.com)"
  confirm "Create the key for '${name} <${email}>'? The UID cannot be changed once the key is on the registry." \
    || die "aborted"

  local outdir="release-key-$(date +%Y%m%d)"
  [ ! -e "${outdir}" ] || die "${outdir} already exists; move it away first"

  info "Generating an RSA 4096 key for '${name} <${email}>' (no expiry)"
  read_passphrase confirm
  new_gnupghome

  # Parameters go through a pipe, so the passphrase never touches the disk.
  printf '%s\n' \
    "Key-Type: RSA" "Key-Length: 4096" "Key-Usage: sign" \
    "Name-Real: ${name}" "Name-Email: ${email}" \
    "Expire-Date: 0" "Passphrase: ${PASSPHRASE}" "%commit" \
    | g --pinentry-mode loopback --gen-key

  local fpr
  fpr="$(g --with-colons --list-secret-keys | awk -F: '/^fpr:/ {print $10; exit}')"
  [ -n "${fpr}" ] || die "key generation failed"

  (umask 077 && mkdir "${outdir}")
  printf '%s' "${PASSPHRASE}" \
    | g --pinentry-mode loopback --passphrase-fd 0 --armor --export-secret-keys "${fpr}" \
    > "${outdir}/private.asc"
  g --armor --export "${fpr}" > "${outdir}/public.asc"
  printf '%s\n' "${fpr}" > "${outdir}/fingerprint.txt"
  chmod 600 "${outdir}"/*

  ok "Key ${fpr} written to ${outdir}/ (private.asc, public.asc, fingerprint.txt)"
  warn "Store private.asc and the passphrase in the team vault NOW."
  warn "Delete ${outdir}/private.asc once 'secrets' has run."
}

# --- 2. secrets --------------------------------------------------------------

cmd_secrets() {
  need gh gpg gpgconf
  local dir="${1:-}"
  [ -n "${dir}" ] && [ -f "${dir}/private.asc" ] \
    || die "usage: release.sh secrets <dir containing private.asc>"

  read_passphrase
  info "Checking the passphrase unlocks the key (test signature in a throwaway keyring)"
  new_gnupghome
  g --import "${dir}/private.asc"
  printf '%s' "${PASSPHRASE}" \
    | g --pinentry-mode loopback --passphrase-fd 0 --detach-sign --output /dev/null "${dir}/public.asc" \
    || die "the passphrase does not unlock this key"
  ok "passphrase is correct"

  confirm "Set GPG_PRIVATE_KEY and GPG_PASSPHRASE on ${REPO}?" || die "aborted"
  gh secret set GPG_PRIVATE_KEY --repo "${REPO}" < "${dir}/private.asc"
  printf '%s' "${PASSPHRASE}" | gh secret set GPG_PASSPHRASE --repo "${REPO}"
  ok "secrets set"

  if gh secret list --repo "${REPO}" | awk '{print $1}' | grep -qx GPG_FINGERPRINT; then
    if confirm "Delete the unused GPG_FINGERPRINT secret?"; then
      gh secret delete GPG_FINGERPRINT --repo "${REPO}"
      ok "GPG_FINGERPRINT deleted"
    fi
  fi
}

# --- 3. tag ------------------------------------------------------------------

cmd_tag() {
  need gh git
  local version="${1:-}"; check_version "${version}"

  local secrets
  secrets="$(gh secret list --repo "${REPO}" | awk '{print $1}')"
  echo "${secrets}" | grep -qx GPG_PRIVATE_KEY || die "GPG_PRIVATE_KEY is not set; run 'secrets' first"
  echo "${secrets}" | grep -qx GPG_PASSPHRASE  || die "GPG_PASSPHRASE is not set; run 'secrets' first"

  git fetch --quiet --tags origin main
  if git rev-parse -q --verify "refs/tags/${version}" >/dev/null; then
    die "tag ${version} already exists"
  fi
  local sha
  sha="$(git rev-parse origin/main)"
  local ci
  ci="$(gh run list --repo "${REPO}" --workflow test.yml --commit "${sha}" -L1 \
    --json status,conclusion -q '.[0] | if . == null then "not found" elif .status != "completed" then .status else .conclusion end' || true)"
  [ "${ci}" = "success" ] || warn "the test workflow on origin/main (${sha:0:7}) is '${ci:-not found}', not success"

  confirm "Tag origin/main (${sha:0:7}) as ${version} and push it? This starts the release workflow." \
    || die "aborted"
  git tag -a "${version}" -m "${version}" "${sha}"
  git push origin "refs/tags/${version}"
  ok "pushed ${version}"

  info "Waiting for the release workflow to start"
  local run_id="" i
  for i in $(seq 1 20); do
    run_id="$(gh run list --repo "${REPO}" --workflow release.yml --commit "${sha}" -L1 --json databaseId -q '.[0].databaseId' || true)"
    [ -n "${run_id}" ] && break
    sleep 5
  done
  [ -n "${run_id}" ] || die "release workflow did not start; check the Actions tab"
  gh run watch "${run_id}" --repo "${REPO}" --exit-status --interval 15 \
    || die "release workflow failed: gh run view ${run_id} --repo ${REPO} --log-failed"
  ok "release workflow succeeded; a draft release ${version} exists"
}

# --- 4. publish --------------------------------------------------------------

cmd_publish() {
  need gh jq
  local version="${1:-}"; check_version "${version}"
  local v="${version#v}"
  local assets
  assets="$(gh release view "${version}" --repo "${REPO}" --json assets,isDraft \
    -q '(.isDraft|tostring), (.assets[].name)')" || die "no release ${version}"

  local missing=0 p
  for p in ${REQUIRED_PLATFORMS}; do
    echo "${assets}" | grep -qx "terraform-provider-popsink_${v}_${p}.zip" \
      || { warn "missing zip for ${p}"; missing=1; }
  done
  for f in SHA256SUMS SHA256SUMS.sig manifest.json; do
    echo "${assets}" | grep -qx "terraform-provider-popsink_${v}_${f}" \
      || { warn "missing terraform-provider-popsink_${v}_${f}"; missing=1; }
  done
  for f in terraform opentofu; do
    echo "${assets}" | grep -qx "popsink-mirror_${v}_${f}.zip" \
      || { warn "missing popsink-mirror_${v}_${f}.zip"; missing=1; }
  done
  [ "${missing}" -eq 0 ] || die "the release is incomplete; do not publish it"
  ok "all registry artifacts are attached"

  # The registry rejects a version whose manifest is not in the signed SHA256SUMS.
  if ! gh release download "${version}" --repo "${REPO}" \
      -p "terraform-provider-popsink_${v}_SHA256SUMS" -O - \
      | grep -q "terraform-provider-popsink_${v}_manifest.json\$"; then
    die "SHA256SUMS does not list the manifest.json; the registry would reject ${version}"
  fi
  ok "SHA256SUMS covers the manifest"

  if [ "$(echo "${assets}" | head -1)" != "true" ]; then
    ok "${version} is already published"
    return 0
  fi
  warn "A version published on the Terraform Registry can never be replaced."
  confirm "Publish the draft release ${version}?" || die "aborted"
  gh release edit "${version}" --repo "${REPO}" --draft=false
  ok "${version} published: https://github.com/${REPO}/releases/tag/${version}"
}

# --- 5. registry -------------------------------------------------------------

cmd_registry() {
  local dir="${1:-}"
  if curl -fsS -o /dev/null "${REGISTRY_API}/versions" 2>/dev/null; then
    ok "${PROVIDER} is already registered on the Terraform Registry"
    return 0
  fi
  info "The Terraform Registry has no API for this; do it in the browser:"
  cat <<EOF
  1. Sign in at https://registry.terraform.io/ with GitHub and grant access to the Popsink org.
  2. Settings -> Signing keys -> add the public key for the 'popsink' namespace
     ${dir:+(file: ${dir}/public.asc)}
  3. Publish -> Provider -> select ${REPO}.
EOF
  if [ -n "${dir}" ] && [ -f "${dir}/public.asc" ] && command -v pbcopy >/dev/null; then
    pbcopy < "${dir}/public.asc" && ok "public key copied to the clipboard"
  fi
  command -v open >/dev/null && open "https://registry.terraform.io/publish/provider" || true
  printf 'Press Enter once the provider is published on the registry... '
  read -r _
}

# --- 6. verify ---------------------------------------------------------------

cmd_verify() {
  need curl jq
  local version="${1:-}"; check_version "${version}"
  local v="${version#v}" platforms="" i

  info "Waiting for ${PROVIDER} ${v} on the registry (up to 10 min)"
  for i in $(seq 1 40); do
    platforms="$(curl -fsS "${REGISTRY_API}/versions" 2>/dev/null \
      | jq -r --arg v "${v}" '.versions[] | select(.version == $v) | .platforms[] | "\(.os)_\(.arch)"' || true)"
    [ -n "${platforms}" ] && break
    sleep 15
  done
  [ -n "${platforms}" ] || die "${v} is not on the registry yet; try 'Resync' on the provider page"

  local missing=0 p
  for p in ${REQUIRED_PLATFORMS}; do
    echo "${platforms}" | grep -qx "${p}" && ok "registry lists ${p}" || { warn "registry is missing ${p}"; missing=1; }
  done
  [ "${missing}" -eq 0 ] || die "some platforms are missing"

  if ! command -v terraform >/dev/null; then
    warn "terraform not installed; skipping the 'terraform init' check"
    return 0
  fi
  local work out
  work="$(mktemp -d -t popsink-tf-init.XXXXXX)"
  cat > "${work}/main.tf" <<EOF
terraform {
  required_providers {
    popsink = {
      source  = "${PROVIDER}"
      version = "${v}"
    }
  }
}
EOF
  out="$(cd "${work}" && terraform init -no-color 2>&1)" || { echo "${out}"; rm -rf "${work}"; die "terraform init failed"; }
  rm -rf "${work}"
  echo "${out}" | grep -i "popsink/popsink v${v}"
  echo "${out}" | grep -qi "signed" || die "terraform init did not report a signed provider"
  ok "terraform init installed a signed ${PROVIDER} ${v} on $(uname -s)/$(uname -m)"
}

# --- all ---------------------------------------------------------------------

cmd_all() {
  local version="${1:-}"; check_version "${version}"
  local dir="release-key-$(date +%Y%m%d)"
  if [ -f "${dir}/private.asc" ] || confirm "No key in ${dir}/. Generate one now?"; then
    [ -f "${dir}/private.asc" ] || cmd_keygen
  else
    printf 'Directory with private.asc/public.asc: '; read -r dir
  fi
  cmd_secrets "${dir}"
  cmd_tag "${version}"
  cmd_publish "${version}"
  cmd_registry "${dir}"
  cmd_verify "${version}"
  ok "Done. Remember: move ${dir}/private.asc to the vault and delete it here."
}

# --- main --------------------------------------------------------------------

usage() { sed -n '3,16p' "$0" | sed 's/^# \{0,1\}//'; exit "${1:-0}"; }

case "${1:-}" in
  keygen)   cmd_keygen ;;
  secrets)  shift; cmd_secrets "$@" ;;
  tag)      shift; cmd_tag "$@" ;;
  publish)  shift; cmd_publish "$@" ;;
  registry) shift; cmd_registry "$@" ;;
  verify)   shift; cmd_verify "$@" ;;
  all)      shift; cmd_all "$@" ;;
  -h|--help|help) usage 0 ;;
  *) usage 1 ;;
esac
