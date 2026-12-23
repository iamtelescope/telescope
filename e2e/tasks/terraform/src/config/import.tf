terraform {
  required_providers {
    telescope = {
      source = "iamtelescope/telescope"
    }
  }
}

provider "telescope" {}

resource "telescope_group" "ops" {
  slug = "tf-ops"
  name = "TF operators"
}

resource "telescope_role" "reader" {
  kind        = "connection"
  slug        = "tf-reader"
  name        = "TF reader"
  permissions = ["read", "use"]
}

resource "telescope_role_binding" "ops_reader" {
  resource_kind = "connection"
  resource_name = "tf-docker"
  subject_kind  = "group"
  subject_name  = "tf-ops"
  role          = "tf-reader"
}

resource "telescope_saved_view" "recent" {
  source = "tf-containers"
  slug   = "recent"
  scope  = "source"
  name   = "Recent"
  start  = "now-1h"
  end    = "now"
}
