package discovery

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jnesspace/spacebridge/internal/client"
	"github.com/jnesspace/spacebridge/pkg/config"
)

func TestDiscoverStacksPreservesVendorSettings(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct{ Query string }
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(request.Query, "apiKeyUser") {
			io.WriteString(w, `{"data":{"apiKeyUser":{"jwt":"example-token"}}}`)
			return
		}
		for _, field := range []string{"... on StackConfigVendorOpenTofu", "openTofuWorkflowTool:", "externalStateAccessEnabled", "... on StackConfigVendorAnsible", "playbook"} {
			if !strings.Contains(request.Query, field) {
				t.Errorf("stack query lacks %q", field)
			}
		}
		io.WriteString(w, `{"data":{"stacks":[
			{"id":"tofu","vendorConfig":{"__typename":"StackConfigVendorOpenTofu","version":"1.11.4","openTofuWorkflowTool":"OPENTOFU","externalStateAccessEnabled":true,"concise":true}},
			{"id":"ansible-a","vendorConfig":{"__typename":"StackConfigVendorAnsible","playbook":"a.yml"}},
			{"id":"ansible-b","vendorConfig":{"__typename":"StackConfigVendorAnsible","playbook":"b.yml"}}
		]}}`)
	}))
	defer server.Close()
	c, err := client.New(config.AccountConfig{URL: server.URL, KeyID: "example-key", SecretKey: "test-secret"})
	if err != nil {
		t.Fatal(err)
	}
	stacks, err := New(c).DiscoverStacks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(stacks) != 3 {
		t.Fatalf("expected 3 stacks, got %d", len(stacks))
	}
	tofu := stacks[0]
	if tofu.OpenTofu == nil || !tofu.OpenTofu.Concise || !tofu.ExternalStateAccessEnabled ||
		tofu.TerraformVersion == nil || *tofu.TerraformVersion != "1.11.4" ||
		tofu.WorkflowTool == nil || *tofu.WorkflowTool != "OPENTOFU" {
		t.Errorf("OpenTofu configuration missing from discovered stack: %+v", tofu)
	}
	if stacks[1].Ansible == nil || stacks[1].Ansible.Playbook != "a.yml" ||
		stacks[2].Ansible == nil || stacks[2].Ansible.Playbook != "b.yml" {
		t.Error("discovery did not preserve each stack's playbook")
	}
}
