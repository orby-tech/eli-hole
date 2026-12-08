terraform {
  required_providers {
    elihole = {
      source  = "registry.opentofu.org/orby/elihole"
      version = "~> 0.1"
    }
  }
}

# endpoint/api_key may also come from ELIHOLE_ENDPOINT / ELIHOLE_API_KEY.
provider "elihole" {
  endpoint = "http://elihole-master:4410"
  api_key  = var.elihole_api_key
}

variable "elihole_api_key" {
  type      = string
  sensitive = true
}

resource "elihole_adlist" "stevenblack" {
  address = "https://raw.githubusercontent.com/StevenBlack/hosts/master/hosts"
  comment = "StevenBlack unified hosts"
}

resource "elihole_blocked_domain" "tracker" {
  domain = "*.tracker.example"
  type   = "wildcard"
}

resource "elihole_allowed_domain" "analytics" {
  domain  = "analytics.google.com"
  comment = "needed for GA dashboards"
}

resource "elihole_local_dns_record" "nas" {
  domain = "nas.lan"
  target = "192.168.1.10" # type defaults to "A"
}

resource "elihole_local_dns_record" "files" {
  domain = "files.lan"
  type   = "CNAME"
  target = "nas.lan"
}

# Singleton. Destroy leaves the instance's settings unchanged (state only).
resource "elihole_settings" "this" {
  upstreams = ["1.1.1.1:53", "1.0.0.1:53", "[2606:4700:4700::1111]:53"]
  cache_ttl = 300
}

# Import existing objects:
#   tofu import elihole_adlist.stevenblack https://raw.githubusercontent.com/StevenBlack/hosts/master/hosts
#   tofu import elihole_blocked_domain.tracker 'wildcard:*.tracker.example'
#   tofu import elihole_allowed_domain.analytics 42
#   tofu import elihole_local_dns_record.nas A:nas.lan
#   tofu import elihole_settings.this settings
