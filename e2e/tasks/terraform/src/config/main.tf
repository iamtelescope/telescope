terraform {
  required_providers {
    telescope = {
      source = "iamtelescope/telescope"
    }
  }
}

provider "telescope" {}

resource "telescope_connection" "docker" {
  slug        = "tf-docker"
  name        = "TF Docker"
  description = "Made by Terraform"

  docker = {
    address = "unix:///var/run/docker.sock"
  }
}

resource "telescope_source" "containers" {
  slug            = "tf-containers"
  name            = "TF containers"
  connection_slug = telescope_connection.docker.slug

  docker = {}
}

resource "telescope_role" "reader" {
  kind        = "connection"
  slug        = "tf-reader"
  name        = "TF reader"
  permissions = ["read", "use"]
}

resource "telescope_group" "ops" {
  slug = "tf-ops"
  name = "TF operators"
}

resource "telescope_service_account" "ci" {
  slug        = "tf-ci"
  description = "Made by Terraform"
}

resource "telescope_service_account_token" "ci" {
  service_account = telescope_service_account.ci.slug
  slug            = "deploy"
  name            = "Deploy"
}

resource "telescope_group_member" "ci" {
  group       = telescope_group.ops.slug
  member_kind = "service_account"
  member_name = telescope_service_account.ci.slug
}

resource "telescope_role_binding" "ops_reader" {
  resource_kind = "connection"
  resource_name = telescope_connection.docker.slug
  subject_kind  = "group"
  subject_name  = telescope_group.ops.slug
  role          = telescope_role.reader.slug
}

resource "telescope_guardrails" "existing" {
  resource_kind  = "connection"
  resource_name  = "tf-existing"
  timeout        = "45s"
  max_concurrent = 7
}

resource "telescope_saved_view" "recent" {
  source = telescope_source.containers.slug
  slug   = "recent"
  scope  = "source"
  name   = "Recent"
  start  = "now-1h"
  end    = "now"
}

resource "telescope_system_settings" "this" {
  mcp_access = "everyone"
}

output "token" {
  value     = telescope_service_account_token.ci.secret
  sensitive = true
}
