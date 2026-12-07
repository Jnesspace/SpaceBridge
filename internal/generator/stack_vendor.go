package generator

import (
	"fmt"
	"strings"

	"github.com/jnesspace/spacebridge/internal/models"
)

// writeStackVendor renders only the provider settings for the stack's vendor.
// Older manifests store Terraform settings at the top level without a vendor type.
func writeStackVendor(sb *strings.Builder, stack models.Stack) error {
	vendor := stack.VendorType
	if vendor == "" && (stack.TerragruntVersion != nil || stack.IsTerragrunt()) {
		vendor = "StackConfigVendorTerragrunt"
	}
	switch vendor {
	case "", "StackConfigVendorTerraform":
		writeOptionalString(sb, "  terraform_version", stack.TerraformVersion)
		if stack.WorkflowTool != nil && *stack.WorkflowTool != "TERRAFORM" {
			writeOptionalString(sb, "  terraform_workflow_tool", stack.WorkflowTool)
		}
		writeOptionalString(sb, "  terraform_workspace", stack.Workspace)
		writeOptionalBool(sb, "  terraform_smart_sanitization", stack.UseSmartSanitization)
		fmt.Fprintf(sb, "  terraform_external_state_access = %t\n", stack.ExternalStateAccessEnabled)
	case "StackConfigVendorOpenTofu":
		sb.WriteString("  opentofu {\n")
		writeOptionalString(sb, "    version", stack.TerraformVersion)
		writeOptionalString(sb, "    workflow_tool", stack.WorkflowTool)
		writeOptionalString(sb, "    workspace", stack.Workspace)
		writeOptionalBool(sb, "    use_smart_sanitization", stack.UseSmartSanitization)
		fmt.Fprintf(sb, "    external_state_access = %t\n", stack.ExternalStateAccessEnabled)
		if stack.OpenTofu != nil {
			fmt.Fprintf(sb, "    enable_cpu_profiling = %t\n", stack.OpenTofu.EnableCPUProfiling)
			fmt.Fprintf(sb, "    logging {\n      concise = %t\n    }\n", stack.OpenTofu.Concise)
		}
		sb.WriteString("  }\n")
	case "StackConfigVendorTerragrunt":
		sb.WriteString("  terragrunt {\n")
		if stack.WorkflowTool == nil || *stack.WorkflowTool != "MANUALLY_PROVISIONED" {
			writeOptionalString(sb, "    terraform_version", stack.TerraformVersion)
		}
		writeOptionalString(sb, "    terragrunt_version", stack.TerragruntVersion)
		if stack.WorkflowTool != nil && *stack.WorkflowTool != "TERRAGRUNT" {
			writeOptionalString(sb, "    tool", stack.WorkflowTool)
		}
		writeOptionalBool(sb, "    use_smart_sanitization", stack.UseSmartSanitization)
		manageState := stack.ManagesStateFile
		if options := stack.Terragrunt; options != nil {
			manageState = options.UseStateManagement
			fmt.Fprintf(sb, "    use_run_all = %t\n", options.UseRunAll)
			fmt.Fprintf(sb, "    skip_replan = %t\n", options.SkipReplan)
			writeOptionalBool(sb, "    prefix_resource_names_with_module_name", options.PrefixResourceNamesWithModuleName)
		}
		fmt.Fprintf(sb, "    use_state_management = %t\n  }\n", manageState)
	case "StackConfigVendorAnsible":
		if stack.Ansible == nil || stack.Ansible.Playbook == "" {
			return fmt.Errorf("missing Ansible playbook in manifest; re-export the stack")
		}
		sb.WriteString("  ansible {\n")
		writeVendorString(sb, "    playbook", stack.Ansible.Playbook)
		sb.WriteString("  }\n")
	case "StackConfigVendorKubernetes":
		sb.WriteString("  kubernetes {\n")
		if k := stack.Kubernetes; k != nil {
			writeOptionalString(sb, "    namespace", &k.Namespace)
			writeOptionalString(sb, "    kubectl_version", &k.KubectlVersion)
			writeOptionalString(sb, "    kubernetes_workflow_tool", &k.KubernetesWorkflowTool)
		}
		sb.WriteString("  }\n")
	case "StackConfigVendorPulumi":
		if stack.Pulumi == nil {
			return fmt.Errorf("missing Pulumi settings in manifest; re-export the stack")
		}
		sb.WriteString("  pulumi {\n")
		writeVendorString(sb, "    login_url", stack.Pulumi.LoginURL)
		writeVendorString(sb, "    stack_name", stack.Pulumi.StackName)
		sb.WriteString("  }\n")
	case "StackConfigVendorCloudFormation":
		if stack.CloudFormation == nil {
			return fmt.Errorf("missing CloudFormation settings in manifest; re-export the stack")
		}
		cf := stack.CloudFormation
		sb.WriteString("  cloudformation {\n")
		writeVendorString(sb, "    region", cf.Region)
		writeVendorString(sb, "    template_bucket", cf.TemplateBucket)
		writeVendorString(sb, "    stack_name", cf.StackName)
		writeVendorString(sb, "    entry_template_file", cf.EntryTemplateFile)
		sb.WriteString("  }\n")
	default:
		return fmt.Errorf("unsupported stack vendor %q", vendor)
	}
	return nil
}

func writeOptionalString(sb *strings.Builder, attribute string, value *string) {
	if value != nil && *value != "" {
		writeVendorString(sb, attribute, *value)
	}
}

func writeVendorString(sb *strings.Builder, attribute, value string) {
	fmt.Fprintf(sb, "%s = %s\n", attribute, hclString(value))
}

func writeOptionalBool(sb *strings.Builder, attribute string, value *bool) {
	if value != nil {
		fmt.Fprintf(sb, "%s = %t\n", attribute, *value)
	}
}
