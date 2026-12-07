package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestGenerateDefaultSpaceLayout(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "manifest.json")
	const manifest = `{
	  "spaces":[
	    {"id":"root","name":"Root"},
	    {"id":"team","name":"Team","parentSpace":"root"},
	    {"id":"app","name":"App","parentSpace":"team"},
	    {"id":"db","name":"DB","parentSpace":"team"},
	    {"id":"outside","name":"Outside","parentSpace":"root"}
	  ],
	  "stacks":[
	    {"id":"api","name":"API","repository":"example","branch":"main","space":"app","vendorType":"StackConfigVendorTerraform","autodeploy":true,
	     "attachedContexts":[{"contextId":"common"}],"dependsOn":[{"dependsOnStackId":"external"}]},
	    {"id":"database","name":"Database","repository":"example","branch":"main","space":"db","vendorType":"StackConfigVendorTerraform",
	     "dependsOn":[{"dependsOnStackId":"api"}],"attachedPolicies":[{"policyId":"rules"}]},
	    {"id":"external","name":"External","repository":"example","branch":"main","space":"outside"}
	  ],
	  "contexts":[{"id":"common","name":"Common","space":"root","config":[{"type":"ENVIRONMENT_VARIABLE","id":"PASSWORD","writeOnly":true}]}],
	  "policies":[{"id":"rules","name":"Rules","space":"db","type":"PLAN","body":"package spacelift"}]
	}`
	if err := os.WriteFile(input, []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "out")
	cmd := newGenerateCmd()
	cmd.SetArgs([]string{"-m", input, "-o", output, "--space", "team", "--disabled"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}

	var layout struct {
		Projects map[string]struct {
			Space   string   `json:"space"`
			Path    string   `json:"project_root"`
			Sources []string `json:"sources"`
		} `json:"projects"`
	}
	read := func(path string) string {
		t.Helper()
		contents, err := os.ReadFile(filepath.Join(output, path))
		if err != nil {
			t.Fatal(err)
		}
		return string(contents)
	}
	if err := json.Unmarshal([]byte(read("bootstrap/layout.json")), &layout); err != nil {
		t.Fatal(err)
	}
	wantSources := map[string][]string{
		"space_root": {}, "space_app": {}, "space_db": {},
		"links_app": {"space_app", "space_root"}, "links_db": {"space_app", "space_db"},
	}
	if len(layout.Projects) != len(wantSources) {
		t.Errorf("unexpected admin stack projects: %+v", layout.Projects)
	}
	for key, sources := range wantSources {
		project, ok := layout.Projects[key]
		if !ok || !reflect.DeepEqual(project.Sources, sources) {
			t.Errorf("%s sources = %v, want %v", key, project.Sources, sources)
		}
	}
	for path, want := range map[string][]string{
		"bootstrap/space_app.tf":                   {`resource "spacelift_space" "app"`, "spacelift_space.team.id"},
		"spaces/app/stack_api.tf":                  {`resource "spacelift_stack" "api"`, `resource "spacelift_stack_activator"`, `data.spacelift_stack.external_dependency["external"].id`},
		"spaces/app/inputs.tf":                     {`output "resource_ids"`, "spacelift_stack.api.id", `data "spacelift_stack" "external_dependency"`},
		"spaces/db/stack_database.tf":              {`resource "spacelift_stack" "database"`, `resource "spacelift_policy_attachment"`, "spacelift_policy.rules.id"},
		"spaces/root/context_common.tf":            {`resource "spacelift_context" "common"`, `resource "spacelift_environment_variable"`},
		"spaces/root/inputs.tf":                    {`output "resource_ids"`, "spacelift_context.common.id"},
		"spaces/root/secrets.auto.tfvars.template": {"secret_common_"},
		"links/app/stack_api.tf":                   {`resource "spacelift_context_attachment"`, `var.ids_space_root["spacelift_context.common"]`, `var.ids_space_app["spacelift_stack.api"]`},
		"links/db/stack_database.tf":               {`resource "spacelift_stack_dependency"`, `var.ids_space_app["spacelift_stack.api"]`, `var.ids_space_db["spacelift_stack.database"]`},
	} {
		content := read(path)
		for _, item := range want {
			if !strings.Contains(content, item) {
				t.Errorf("%s missing %q", path, item)
			}
		}
	}
	for _, path := range []string{"main.tf", "spaces/team", "spaces/outside", "bootstrap/space_outside.tf", "spaces/app/secrets.auto.tfvars.template", "links/app/secrets.auto.tfvars.template"} {
		if _, err := os.Stat(filepath.Join(output, path)); !os.IsNotExist(err) {
			t.Errorf("unexpected generated path %s (stat: %v)", path, err)
		}
	}
}

func TestGenerateRejectsUnknownLayoutBeforeDiscovery(t *testing.T) {
	cmd := newGenerateCmd()
	cmd.SetArgs([]string{"--layout", "typo"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "unknown layout") {
		t.Fatalf("unexpected result for invalid layout: %v", err)
	}
}
