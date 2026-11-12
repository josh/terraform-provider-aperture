# terraform-provider-aperture

Terraform provider for managing the config of a Tailscale Aperture gateway. It reads and replaces the whole config through the gateway's `/config` endpoint, using the `ETag` from the read as `If-Match` on the write.

## Usage

```terraform
provider "aperture" {
  base_url = "http://aperture.example.com/aperture"
}

resource "aperture_config" "main" {
  config = {
    providers = {
      anthropic = {
        baseurl = "https://api.anthropic.com"
        apikey  = var.anthropic_api_key
      }
    }
    grants = [
      {
        src          = ["*"]
        capabilities = [{ role = "user", models = "**" }]
      },
    ]
  }
}
```

`config` is the whole gateway config as a plain object, using Aperture's own keys. Credentials go inline where Aperture expects them. When they come from a sensitive variable or data source, plans hide each one on its own while the rest of the config stays readable.

On read, the gateway returns credentials as `keyid:` previews. A preview that matches the credential in state reads back as that credential, so unchanged secrets don't show up as drift. A credential rotated on the gateway doesn't match, so it shows as a change.

Plans are checked against the gateway's `/config:validate` endpoint, so the gateway rejects an invalid config at plan time instead of during apply.

Destroying `aperture_config` only removes it from state. The gateway keeps its current config.
