package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jnesspace/spacebridge/internal/discovery"
	"github.com/jnesspace/spacebridge/internal/generator"
	"github.com/jnesspace/spacebridge/internal/models"
)

func TestGenerateFilteredSpaceFlat(t *testing.T) {
	root, parent, selected := "root", "parent", "selected"
	m := &discovery.Manifest{
		Spaces: []models.Space{
			{ID: root}, {ID: parent, ParentSpace: &root}, {ID: selected, ParentSpace: &parent},
			{ID: "child", ParentSpace: &selected}, {ID: "sibling", ParentSpace: &parent}, {ID: "shared", ParentSpace: &root},
		},
		Stacks: []models.Stack{
			{
				ID: "one", Space: selected,
				DependsOn:                 []models.StackDependency{{DependsOnStackID: "two"}, {DependsOnStackID: "outside"}},
				AttachedContexts:          []models.ContextAttachment{{ContextID: "common"}},
				AttachedPolicies:          []models.PolicyAttachment{{PolicyID: "common"}},
				AttachedAWSIntegrations:   []models.AWSIntegrationAttachment{{IntegrationID: "common"}},
				AttachedAzureIntegrations: []models.AzureIntegrationAttachment{{IntegrationID: "common"}},
			},
			{ID: "two", Space: "child", DependsOn: []models.StackDependency{{DependsOnStackID: "outside"}}},
			{ID: "outside", Space: "sibling"}, {ID: "unrelated", Space: parent},
		},
		Contexts:          []models.Context{{ID: "common", Space: "shared"}, {ID: "unused", Space: "shared"}, {ID: "local", Space: "child"}},
		Policies:          []models.Policy{{ID: "common", Space: root}, {ID: "unused", Space: parent}},
		AWSIntegrations:   []models.AWSIntegration{{ID: "common", Space: parent}, {ID: "unused", Space: root}},
		AzureIntegrations: []models.AzureIntegration{{ID: "common", Space: "shared"}, {ID: "unused", Space: "sibling"}},
	}
	filtered, err := filterManifestBySpace(m, selected)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := generator.New(filtered, dir).GenerateFlat(); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(dir, "main.tf"))
	if err != nil {
		t.Fatal(err)
	}
	hcl := string(content)
	for _, want := range []string{
		`resource "spacelift_space" "parent"`, `resource "spacelift_space" "selected"`,
		`resource "spacelift_space" "child"`, `resource "spacelift_space" "shared"`,
		`resource "spacelift_stack" "one"`, `resource "spacelift_stack" "two"`,
		`resource "spacelift_context" "local"`, `resource "spacelift_context" "common"`,
		`resource "spacelift_policy" "common"`, `resource "spacelift_aws_integration" "common"`,
		`resource "spacelift_azure_integration" "common"`,
		"= spacelift_stack.two.id", `= data.spacelift_stack.external_dependency["outside"].id`,
	} {
		if !strings.Contains(hcl, want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, unwanted := range []string{`"sibling"`, `"unused"`, `"unrelated"`, `resource "spacelift_stack" "outside"`} {
		if strings.Contains(hcl, unwanted) {
			t.Errorf("unexpected %s", unwanted)
		}
	}
	if count := strings.Count(hcl, `"outside" = "outside"`); count != 1 {
		t.Errorf("got %d external lookup entries for one shared dependency", count)
	}
}

func TestFilterManifestEmptyAndImplicitRootSpaces(t *testing.T) {
	// Older manifests can omit the root and the parent of a top-level space.
	m := &discovery.Manifest{
		Spaces:   []models.Space{{ID: "empty"}, {ID: "other"}},
		Stacks:   []models.Stack{{ID: "legacy"}},
		Contexts: []models.Context{{ID: "legacy"}},
	}
	for _, tc := range []struct {
		id   string
		want int
	}{{"empty", 1}, {"root", 2}} {
		got, err := filterManifestBySpace(m, tc.id)
		if err != nil || len(got.Spaces) != tc.want {
			t.Fatalf("filter %q: got %+v, error %v", tc.id, got, err)
		}
		if tc.id == "root" && (len(got.Stacks) != 1 || len(got.Contexts) != 1) {
			t.Errorf("implicit root resources missing: %+v", got)
		}
	}
	if _, err := filterManifestBySpace(m, "unknown"); err == nil {
		t.Fatal("unknown space accepted")
	}
}

func TestFilterManifestMissingRequiredResource(t *testing.T) {
	m := &discovery.Manifest{
		Stacks: []models.Stack{{ID: "one", Space: "root", AttachedContexts: []models.ContextAttachment{{ContextID: "missing"}}}},
	}
	if _, err := filterManifestBySpace(m, "root"); err == nil || !strings.Contains(err.Error(), `context "missing"`) {
		t.Fatalf("expected missing context diagnostic, got %v", err)
	}
}
