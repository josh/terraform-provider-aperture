# terraform-provider-aperture

Terraform provider for managing the config of a Tailscale Aperture gateway. It reads and replaces the whole config through the gateway's `/config` endpoint, using the `ETag` from the read as `If-Match` on the write.

## Usage

```terraform
provider "aperture" {
  base_url = "http://aperture.example.com/aperture"
}

resource "aperture_config" "main" {
  config = jsonencode({
    providers = {
      anthropic = {
        baseurl = "https://api.anthropic.com"
      }
    }
  })

  secrets = jsonencode({
    providers = {
      anthropic = {
        apikey = var.anthropic_api_key
      }
    }
  })
}
```

`secrets` is deep-merged into `config` before the write, so credentials stay out of the plain `config` attribute. On read, the gateway returns credentials as `keyid:` previews. Any value whose preview matches the secret in state is dropped from the read config, so secrets don't show up as drift.

Every `secrets` path except the final key must already exist as an object in `config`, and every value must be a string. Plans are checked against the gateway's `/config:validate` endpoint with secrets filled in, so the gateway rejects an invalid config at plan time instead of during apply.

Destroying `aperture_config` only removes it from state. The gateway keeps its current config.
