package generator

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jnesspace/spacebridge/internal/discovery"
	"github.com/jnesspace/spacebridge/internal/models"
)

func TestGeneratedStackActivation(t *testing.T) {
	manifest := &discovery.Manifest{Stacks: []models.Stack{
		{ID: "one", Name: "Example One", Space: "root", Autodeploy: true},
		{ID: "two", Name: "Example Two", Space: "root"},
		{ID: "three", Name: "Example Three", Space: "root", IsDisabled: true, Autodeploy: true},
		{ID: "four", Name: "Example Four", Space: "root", IsDisabled: true},
	}}

	for _, tt := range []struct {
		name     string
		safeMode bool
		on       string
	}{
		{"during_migration", true, "var.migration_complete"},
		{"source_settings", false, "true"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := New(manifest, dir).WithSafeMode(tt.safeMode).GenerateFlat(); err != nil {
				t.Fatal(err)
			}
			mainTF, err := os.ReadFile(filepath.Join(dir, "main.tf"))
			if err != nil {
				t.Fatal(err)
			}
			variablesTF, err := os.ReadFile(filepath.Join(dir, "variables.tf"))
			if err != nil {
				t.Fatal(err)
			}
			hasMigrationDefault := strings.Contains(string(variablesTF), `variable "migration_complete"`) &&
				strings.Contains(string(variablesTF), "default     = false")
			if hasMigrationDefault != tt.safeMode {
				t.Errorf("unexpected migration default in variables.tf: %s", variablesTF)
			}
			for _, want := range []struct{ id, enabled, autodeploy string }{
				{"one", tt.on, tt.on},
				{"two", tt.on, "false"},
				{"three", "false", tt.on},
				{"four", "false", "false"},
			} {
				// Use the stack's ID for both resources even when its display name differs.
				for _, r := range []struct{ resource, attribute, value string }{
					{"spacelift_stack", "autodeploy", want.autodeploy},
					{"spacelift_stack_activator", "enabled", want.enabled},
					{"spacelift_stack_activator", "stack_id", "spacelift_stack." + want.id + ".id"},
				} {
					resource := `resource "` + r.resource + `" "` + want.id + `" {`
					_, block, found := strings.Cut(string(mainTF), resource)
					block, _, _ = strings.Cut(block, "\n}")
					foundAttribute := false
					for _, line := range strings.Split(block, "\n") {
						k, v, ok := strings.Cut(line, "=")
						if ok && strings.TrimSpace(k) == r.attribute && strings.TrimSpace(v) == r.value {
							foundAttribute = true
						}
					}
					if !found || !foundAttribute {
						t.Errorf("expected %s = %s in %s", r.attribute, r.value, resource)
					}
				}
			}
		})
	}
}
