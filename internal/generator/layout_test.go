package generator

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jnesspace/spacebridge/internal/discovery"
	"github.com/jnesspace/spacebridge/internal/models"
)

func TestGenerateKeepsExistingFlatState(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "terraform.tfstate")
	if err := os.WriteFile(state, []byte("existing state"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := New(&discovery.Manifest{}, dir).Generate(); err == nil {
		t.Fatal("generated a second layout alongside existing state")
	}
	got, err := os.ReadFile(state)
	if err != nil || string(got) != "existing state" {
		t.Fatalf("existing state changed: %q, %v", got, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("unexpected output left behind: %v, %v", entries, err)
	}
}

func TestGenerateRejectsAmbiguousOwnership(t *testing.T) {
	manifests := map[string]discovery.Manifest{
		"missing space":       {Stacks: []models.Stack{{ID: "app", Space: "unknown"}}},
		"same project path":   {Spaces: []models.Space{{ID: "team-a"}, {ID: "team_a"}}},
		"same resource label": {Stacks: []models.Stack{{ID: "app-a"}, {ID: "app_a"}}},
		"missing attachment":  {Stacks: []models.Stack{{ID: "app", AttachedContexts: []models.ContextAttachment{{ContextID: "unknown"}}}}},
	}
	for name, manifest := range manifests {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := New(&manifest, dir).Generate(); err == nil {
				t.Fatal("generated configuration with unresolved ownership")
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 0 {
				t.Fatalf("unexpected output left behind: %v, %v", entries, err)
			}
		})
	}
}
