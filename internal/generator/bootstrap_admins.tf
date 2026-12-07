variable "admin_repository" {
  description = "ID of the destination Spacelift repository containing the generated project directories."
  type        = string
  nullable    = false
}

variable "admin_prefix" {
  description = "Name prefix for the generated admin stacks."
  type        = string
  default     = "spacebridge-admin"
}

variable "project_root_prefix" {
  description = "Path from the repository root to the generated directories. Leave empty when they are at the root."
  type        = string
  default     = ""
}

variable "space_admin_role_id" {
  description = "ID of the destination account's built-in Space admin role."
  type        = string
  nullable    = false
}

variable "space_reader_role_id" {
  description = "ID of the destination account's built-in Space reader role, required for cross-space links."
  type        = string
  default     = null
}

locals {
  projects = jsondecode(file("${path.module}/layout.json")).projects
  dependencies = {
    for edge in flatten([
      for consumer, project in local.projects : [
        for source in project.sources : { consumer = consumer, source = source }
      ]
    ]) : "${edge.consumer}/${edge.source}" => edge
  }
}

resource "spacelift_stack" "admin" {
  for_each = local.projects

  name                    = "${var.admin_prefix}-${replace(each.key, "_", "-")}"
  space_id                = local.space_ids[each.value.space]
  repository              = var.admin_repository
  branch                  = "main"
  project_root            = join("/", compact([trim(var.project_root_prefix, "/"), each.value.project_root]))
  terraform_workflow_tool = "OPEN_TOFU"
  manage_state            = true
  autodeploy              = false
  spacelift_repo {}
}

resource "spacelift_role_attachment" "admin" {
  for_each = local.projects

  stack_id = spacelift_stack.admin[each.key].id
  space_id = local.space_ids[each.value.space]
  role_id  = var.space_admin_role_id
}

resource "spacelift_role_attachment" "upstream_reader" {
  for_each = {
    for key, edge in local.dependencies : key => edge
    if local.projects[edge.consumer].space != local.projects[edge.source].space
  }

  stack_id = spacelift_stack.admin[each.value.consumer].id
  space_id = local.space_ids[local.projects[each.value.source].space]
  role_id  = var.space_reader_role_id

  lifecycle {
    precondition {
      condition     = try(trimspace(var.space_reader_role_id) != "", false)
      error_message = "Set space_reader_role_id to the destination Space reader role ID for cross-space links."
    }
  }
}

resource "spacelift_environment_variable" "space_id" {
  for_each = local.projects

  stack_id   = spacelift_stack.admin[each.key].id
  name       = "TF_VAR_space_id"
  value      = local.space_ids[each.value.space]
  write_only = false
}

resource "spacelift_environment_variable" "space_admin_role_id" {
  for_each = local.projects

  stack_id   = spacelift_stack.admin[each.key].id
  name       = "TF_VAR_space_admin_role_id"
  value      = var.space_admin_role_id
  write_only = false
}

resource "spacelift_stack_dependency" "project" {
  for_each = local.dependencies

  stack_id            = spacelift_stack.admin[each.value.consumer].id
  depends_on_stack_id = spacelift_stack.admin[each.value.source].id
}

resource "spacelift_stack_dependency_reference" "resource_ids" {
  for_each = local.dependencies

  stack_dependency_id = spacelift_stack_dependency.project[each.key].id
  output_name         = "resource_ids"
  input_name          = "TF_VAR_ids_${each.value.source}"
  trigger_always      = false
}
