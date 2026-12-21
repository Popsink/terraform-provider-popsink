# Releasing

This provider is published to the [Terraform Registry](https://registry.terraform.io/providers/popsink/popsink)
as `popsink/popsink`. A release is cut by pushing a `v*` tag, which triggers the
`release` GitHub Actions workflow (GoReleaser + GPG signing). The workflow
creates a **draft** GitHub release; the registry only ingests it once the draft
is published.

## Scripted path

`scripts/release.sh` runs the steps below in order and asks before anything
that leaves your machine (secrets, tag push, publishing the release):

```bash
scripts/release.sh all v0.0.1      # or one step: keygen | secrets | tag | publish | registry | verify
```

It generates the key in a throwaway GnuPG home, writes it to
`release-key-YYYYMMDD/` (git-ignored), and checks the draft's artifacts and the
registry's platforms before reporting success. Registering the provider on the
registry stays a browser step; the script pauses for it.

## Who holds the key

| What | Where | Owner |
| --- | --- | --- |
| Release GPG key (private + passphrase) | Bitwarden, entry `terraform-provider-popsink release GPG key` | Platform team (Alexandre Colella) |
| CI copy of the key | Repo secrets `GPG_PRIVATE_KEY`, `GPG_PASSPHRASE` | Popsink GitHub org owners |
| Public key | Terraform Registry, `popsink` namespace → Signing keys | Popsink GitHub org owners |

Current key: `Popsink Release <support@popsink.com>`, RSA 4096, no expiry,
fingerprint `1C5700F0A435F57209565F000AC925D5E661881D` (created 2026-12-20).

Anyone with write access can cut a release (pushing a tag); only org owners
can publish the draft and manage the key.

## One-time registry onboarding

Performed once by a `Popsink` GitHub organization owner.

1. **Generate the release key** (RSA 4096, with a passphrase). Use a role
   identity, not a personal one:

   ```bash
   gpg --full-generate-key      # name: Popsink Release, email: the team release address
   gpg --list-secret-keys --keyid-format long
   gpg --armor --export-secret-keys <KEY_ID> > private.asc
   gpg --armor --export <KEY_ID> > public.asc
   ```

   Store `private.asc` and the passphrase in the team vault, then delete
   `private.asc` from disk.

2. **Set the CI secrets** (Settings → Secrets and variables → Actions, or):

   ```bash
   gh secret set GPG_PRIVATE_KEY < private.asc
   gh secret set GPG_PASSPHRASE
   gh secret delete GPG_FINGERPRINT   # unused: the workflow derives it from the key
   ```

   The workflow's `Check signing secrets` step fails fast if either secret is
   missing.

3. **Register the provider** on <https://registry.terraform.io/>:
   - Sign in with GitHub and grant the registry app access to the `Popsink` org.
   - Settings → Signing keys → add `public.asc` for the `popsink` namespace.
   - Publish → Provider → select `Popsink/terraform-provider-popsink`.

   The registry needs the repository to be public, named
   `terraform-provider-<name>`, and to have at least one published release
   with the artifacts listed below. It installs a webhook that picks up later
   releases on its own.

## Cutting a release

1. Update `CHANGELOG.md`: move items from `## [Unreleased]` into a new
   `## [x.y.z] - YYYY-MM-DD` section, and merge that to `main`.
2. Make sure `main` is green (the `Release Snapshot` CI job builds every
   platform with GoReleaser, unsigned).
3. Tag `main` and push:

   ```bash
   git switch main && git pull
   git tag -a v0.1.0 -m "v0.1.0"
   git push origin v0.1.0
   ```

4. Wait for the `release` workflow, then review the draft on the GitHub
   releases page: it must hold the zips, `SHA256SUMS`, `SHA256SUMS.sig` and
   `manifest.json`. Publish it.
5. The registry lists the version within a few minutes. If it does not, use
   **Resync** on the provider's registry page.

### First release

Tag `v0.0.1` first to prove the pipeline end to end (secrets, signature,
registry ingestion), then `v0.1.0` once the M1 tickets have landed. A version
on the registry cannot be replaced: to fix a bad release, ship the next patch
version.

## Verifying a release

```hcl
terraform {
  required_providers {
    popsink = {
      source  = "popsink/popsink"
      version = "0.0.1"
    }
  }
}
```

```bash
terraform init
```

`terraform init` must report `Installed popsink/popsink v0.0.1 (self-signed,
key ID <KEY_ID>)` with the Popsink key ID. Check it on linux/amd64,
linux/arm64, darwin/arm64 and windows/amd64, or check that the registry lists
all four:

```bash
curl -s https://registry.terraform.io/v1/providers/popsink/popsink/versions \
  | jq '.versions[] | {version, platforms: [.platforms[] | "\(.os)/\(.arch)"]}'
```

## What GoReleaser produces

`.goreleaser.yml` emits what the registry expects:

- `terraform-provider-popsink_<version>_<os>_<arch>.zip`: one **zip** per
  platform (linux, darwin, windows and freebsd; amd64, arm64, and 386/arm where
  supported).
- `terraform-provider-popsink_<version>_SHA256SUMS`: checksums.
- `terraform-provider-popsink_<version>_SHA256SUMS.sig`: detached GPG
  signature of the checksums.
- `terraform-provider-popsink_<version>_manifest.json`: copied from
  `terraform-registry-manifest.json`, declaring `protocol_versions: ["6.0"]`
  (terraform-plugin-framework, protocol 6).

The `release` workflow then attaches `popsink-mirror_<version>_terraform.zip` and
`popsink-mirror_<version>_opentofu.zip`, built by `scripts/mirror-bundle.sh`
for installs without Internet access. They are left out of `SHA256SUMS`, which
the registries read as the list of platforms; the archives inside are covered
by the signed copy they carry.

## OpenTofu Registry

OpenTofu has its own registry, fed by the same GitHub releases. It takes
submissions **only through its web forms**, not through the API or `gh`. Once,
by a public member of the `Popsink` GitHub organization:

1. [Submit the provider](https://github.com/opentofu/registry/issues/new?template=provider.yml):
   `Popsink/terraform-provider-popsink`.
2. [Submit the signing key](https://github.com/opentofu/registry/issues/new?template=provider_key.yml)
   for the `popsink` namespace: the content of `popsink-release.asc`.

New releases are then picked up on their own. Check with `tofu init` and
`source = "popsink/popsink"`.

## Rotating the key

1. Generate a new key and add its public half to the registry **before**
   removing the old one (old versions stay verifiable with the old key).
2. Replace `popsink-release.asc` (the release workflow fails if it is not the key
   that signed), the key on the OpenTofu Registry, `GPG_PRIVATE_KEY` and `GPG_PASSPHRASE`, update the vault entry.
3. Cut a patch release to confirm signing still works.

## Documentation

Docs live under `docs/` (`index.md`, `resources/*.md`, `data-sources/*.md`)
with the front matter the registry renders; the registry reads them from the
tagged commit. They are **hand-maintained**: the CI `docs` job runs
`go generate ./...`, but no `//go:generate` directive is wired yet, so that step
is a no-op placeholder. Update `docs/` by hand when a schema changes, before
tagging.

Adopting [`tfplugindocs`](https://github.com/hashicorp/terraform-plugin-docs) is
an optional future enhancement: add a `tools.go` pinning the module and a
`//go:generate tfplugindocs generate` directive, then commit the generated
output so the CI diff check passes.
