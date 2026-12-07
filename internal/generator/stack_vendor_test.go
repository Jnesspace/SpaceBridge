package generator

import (
	"strings"
	"testing"

	"github.com/jnesspace/spacebridge/internal/models"
)

func TestGenerateStackVendor(t *testing.T) {
	version := "1.11.4"
	legacyTofu := "OPEN_TOFU"
	nativeTofu := "OPENTOFU"
	terragruntVersion := "1.2.2"
	namespace := "test-workspace"
	smart := false
	tests := []struct {
		name   string
		stack  models.Stack
		want   []string
		absent []string
	}{
		{
			name: "old manifest",
			stack: models.Stack{
				TerraformVersion: &version,
			},
			want:   []string{`terraform_version = "1.11.4"`},
			absent: []string{"opentofu {", "terragrunt {"},
		},
		{
			name: "Terraform OpenTofu workflow",
			stack: models.Stack{
				VendorType:           "StackConfigVendorTerraform",
				WorkflowTool:         &legacyTofu,
				Workspace:            &namespace,
				UseSmartSanitization: &smart,
			},
			want:   []string{`terraform_workflow_tool = "OPEN_TOFU"`, `terraform_workspace = "test-workspace"`, "terraform_smart_sanitization = false"},
			absent: []string{"opentofu {"},
		},
		{
			name: "native OpenTofu",
			stack: models.Stack{
				VendorType:                 "StackConfigVendorOpenTofu",
				TerraformVersion:           &version,
				WorkflowTool:               &nativeTofu,
				ExternalStateAccessEnabled: true,
				OpenTofu:                   &models.OpenTofuOptions{Concise: true},
			},
			want:   []string{"opentofu {", `version = "1.11.4"`, `workflow_tool = "OPENTOFU"`, "external_state_access = true", "concise = true", "enable_cpu_profiling = false"},
			absent: []string{"terraform_version", "terraform_workflow_tool"},
		},
		{
			name: "native Terragrunt",
			stack: models.Stack{
				VendorType:        "StackConfigVendorTerragrunt",
				WorkflowTool:      &legacyTofu,
				TerragruntVersion: &terragruntVersion,
				ManagesStateFile:  true,
				Terragrunt:        &models.TerragruntOptions{UseRunAll: true, UseStateManagement: false},
			},
			want:   []string{"terragrunt {", `    tool = "OPEN_TOFU"`, `    terragrunt_version = "1.2.2"`, "use_run_all = true", "use_state_management = false"},
			absent: []string{"terraform_workflow_tool", "\n  terragrunt_version"},
		},
		{
			name: "legacy Terragrunt",
			stack: models.Stack{
				TerragruntVersion: &terragruntVersion,
				ManagesStateFile:  true,
			},
			want:   []string{"terragrunt {", `    terragrunt_version = "1.2.2"`, "use_state_management = true"},
			absent: []string{"\n  terragrunt_version"},
		},
		{
			name: "Ansible",
			stack: models.Stack{
				VendorType: "StackConfigVendorAnsible",
				Ansible:    &models.AnsibleConfig{Playbook: "site.yml"},
			},
			want:   []string{"ansible {", `playbook = "site.yml"`},
			absent: []string{"terraform_version"},
		},
		{
			name: "Kubernetes",
			stack: models.Stack{
				VendorType: "StackConfigVendorKubernetes",
				Kubernetes: &models.KubernetesConfig{Namespace: "test", KubectlVersion: "1.34.0", KubernetesWorkflowTool: "CUSTOM"},
			},
			want:   []string{"kubernetes {", `namespace = "test"`, `kubectl_version = "1.34.0"`, `kubernetes_workflow_tool = "CUSTOM"`},
			absent: []string{"terraform_version"},
		},
		{
			name: "CloudFormation",
			stack: models.Stack{
				VendorType:     "StackConfigVendorCloudFormation",
				CloudFormation: &models.CloudFormationConfig{Region: "us-west-2", StackName: "example", TemplateBucket: "templates", EntryTemplateFile: "main.yml"},
			},
			want:   []string{"cloudformation {", `region = "us-west-2"`, `stack_name = "example"`, `template_bucket = "templates"`, `entry_template_file = "main.yml"`},
			absent: []string{"terraform_version"},
		},
		{
			name: "Pulumi",
			stack: models.Stack{
				VendorType: "StackConfigVendorPulumi",
				Pulumi:     &models.PulumiConfig{LoginURL: "s3://example", StackName: "test"},
			},
			want:   []string{"pulumi {", `login_url = "s3://example"`, `stack_name = "test"`},
			absent: []string{"terraform_version"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out strings.Builder
			if err := writeStackVendor(&out, tt.stack); err != nil {
				t.Fatal(err)
			}
			hcl := out.String()
			for _, want := range tt.want {
				if !strings.Contains(hcl, want) {
					t.Errorf("missing %q in %s", want, hcl)
				}
			}
			for _, absent := range tt.absent {
				if strings.Contains(hcl, absent) {
					t.Errorf("unexpected %q in %s", absent, hcl)
				}
			}
		})
	}
}

func TestGenerateStackVendorRequiresKnownConfiguration(t *testing.T) {
	for _, vendor := range []string{"StackConfigVendorAnsible", "StackConfigVendorCloudFormation", "StackConfigVendorPulumi", "Unknown"} {
		if _, err := (&Generator{}).generateStack(models.Stack{VendorType: vendor}); err == nil {
			t.Errorf("expected an error for vendor %q without configuration", vendor)
		}
	}
}

func TestAzureIntegrationOmitsComputedFields(t *testing.T) {
	resource := (&Generator{}).generateAzureIntegration(models.AzureIntegration{ApplicationID: "source-app-id", TenantID: "tenant-id"})
	if strings.Contains(resource, "application_id") || !strings.Contains(resource, `tenant_id  = "tenant-id"`) {
		t.Fatalf("unexpected Azure integration configuration:\n%s", resource)
	}
}
