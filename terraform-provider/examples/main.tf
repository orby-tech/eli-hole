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

# Import existing objects:
#   tofu import elihole_adlist.stevenblack https://raw.githubusercontent.com/StevenBlack/hosts/master/hosts
#   tofu import elihole_blocked_domain.tracker 'wildcard:*.tracker.example'
#   tofu import elihole_allowed_domain.analytics 42
