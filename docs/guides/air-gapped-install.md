---
page_title: "Installing without Internet access"
subcategory: "Guides"
description: |-
  Install the provider from a local directory or an internal mirror, and check its signature offline.
---

# Installing without Internet access

From version 0.1.0, each
[release](https://github.com/Popsink/terraform-provider-popsink/releases) has
two bundles holding the provider for every platform:

- `popsink-mirror_<version>_terraform.zip`
- `popsink-mirror_<version>_opentofu.zip`

They differ only by the registry host in their paths. Download the one you need
on a connected machine and carry it over.

## 1. Check the signature

Offline, in the bundle's `<registry host>/popsink/popsink` directory:

```bash
gpg --import popsink-release.asc
gpg --verify terraform-provider-popsink_<version>_SHA256SUMS.sig terraform-provider-popsink_<version>_SHA256SUMS
sha256sum --check --ignore-missing terraform-provider-popsink_<version>_SHA256SUMS
```

`gpg` must report a good signature from this key:

```
1C57 00F0 A435 F572 0956  5F00 0AC9 25D5 E661 881D
```

Compare it with the fingerprint on this page rather than trusting the key in
the bundle alone. The warning that the key is not certified is expected.

Terraform and OpenTofu do not check signatures when they install from a mirror
(`init` prints `unauthenticated`), so this step is yours.

## 2. Install from a directory

Unzip the bundle, for example so that
`/opt/terraform/mirror/registry.terraform.io/popsink/popsink/` exists, and point
the CLI at it in `~/.terraformrc` (`%APPDATA%\terraform.rc` on Windows), or in
the file named by `TF_CLI_CONFIG_FILE`:

```hcl
provider_installation {
  filesystem_mirror {
    path    = "/opt/terraform/mirror"
    include = ["popsink/popsink"]
  }
  direct {
    exclude = ["popsink/popsink"]
  }
}

disable_checkpoint = true
```

With OpenTofu, use the `opentofu` bundle and `~/.tofurc` (`%APPDATA%\tofu.rc` on
Windows); `disable_checkpoint` is not needed.

Drop the `direct` block when nothing may be fetched from the Internet: every
other provider must then be in the mirror too.

Unzip later versions into the same directory; `terraform init` picks the one the
configuration asks for. `index.json` then only describes the last one unzipped,
which matters to a network mirror only.

## 3. Or serve it to a whole network

The same directory is a
[network mirror](https://developer.hashicorp.com/terraform/internals/provider-network-mirror-protocol):
serve it as static files over HTTPS, `.json` files as `application/json`, and
use its URL, with the trailing slash:

```hcl
provider_installation {
  network_mirror {
    url     = "https://mirror.internal.example.com/providers/"
    include = ["popsink/popsink"]
  }
  direct {
    exclude = ["popsink/popsink"]
  }
}
```

To offer several versions, list them all in `index.json`:
`{"versions": {"0.1.0": {}, "0.2.0": {}}}`.

## 4. Use it

```hcl
terraform {
  required_providers {
    popsink = {
      source = "popsink/popsink"
    }
  }
}
```

If the configuration runs on several platforms, record them all in the lock
file:

```bash
terraform providers lock -fs-mirror=/opt/terraform/mirror -platform=linux_amd64 -platform=darwin_arm64 popsink/popsink
```

The provider itself connects to your data-plane's `base_url` only, unless you
use `popsink_deployment` or `popsink_regions`, which need the control plane. For a
certificate issued by an internal CA, see
[TLS and proxies](../index.md#tls-and-proxies).
