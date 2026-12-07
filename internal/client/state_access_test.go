package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/jnesspace/spacebridge/internal/models"
	"github.com/jnesspace/spacebridge/pkg/config"
)

func TestEnableExternalStateAccessPreservesStackSettings(t *testing.T) {
	for _, tc := range []struct{ vendor, key string }{
		{"StackConfigVendorTerraform", "terraform"},
		{"StackConfigVendorOpenTofu", "opentofu"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			var updated bool
			settings := map[string]interface{}{
				"name": "Example", "branch": "main", "repository": "infra", "namespace": "example",
				"repositoryURL": nil, "provider": "GITHUB_ENTERPRISE", "space": "app", "description": "example stack",
				"labels": []interface{}{"shared"}, "projectRoot": "infra", "gitSparseCheckoutPaths": []interface{}{"infra"},
				"additionalProjectGlobs": []interface{}{"modules/**"}, "runnerImage": "example/runner",
				"enableSensitiveOutputUpload": false,
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					Query     string
					Variables struct{ Input map[string]interface{} }
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					return
				}
				switch {
				case strings.Contains(req.Query, "apiKeyUser("):
					w.Write([]byte(`{"data":{"apiKeyUser":{"jwt":"example"}}}`))
				case req.Query == stateAccessQuery:
					current := map[string]interface{}{
						"managesStateFile": true, "workerPool": map[string]string{"id": "pool"},
						"vcsIntegration": map[string]interface{}{"id": "custom", "isDefault": false},
						"vendorConfig":   map[string]interface{}{"__typename": tc.vendor, "workspace": "infra", "version": "1.5.7"},
					}
					for k, v := range settings {
						current[k] = v
					}
					json.NewEncoder(w).Encode(map[string]interface{}{"data": map[string]interface{}{"stack": current}})
				case strings.Contains(req.Query, "stackUpdate("):
					updated = true
					vendorConfig := map[string]interface{}{"externalStateAccessEnabled": true}
					if tc.key == "terraform" {
						vendorConfig["workspace"] = "infra"
						vendorConfig["version"] = "1.5.7"
					}
					want := map[string]interface{}{"workerPool": "pool", "vcsIntegrationId": "custom", "vendorConfig": map[string]interface{}{tc.key: vendorConfig}}
					for k, v := range settings {
						want[k] = v
					}
					if !reflect.DeepEqual(req.Variables.Input, want) {
						t.Errorf("stackUpdate input = %#v, want %#v", req.Variables.Input, want)
					}
					w.Write([]byte(`{"data":{"stackUpdate":{"vendorConfig":{"externalStateAccessEnabled":true}}}}`))
				default:
					t.Error("unexpected operation")
				}
			}))
			defer server.Close()
			c, err := New(config.AccountConfig{URL: server.URL, KeyID: "id", SecretKey: "example"})
			if err != nil {
				t.Fatal(err)
			}
			if err := c.EnableExternalStateAccess(context.Background(), models.Stack{ID: "test", VendorType: tc.vendor}); err != nil {
				t.Fatal(err)
			}
			if !updated {
				t.Fatal("missing stack update")
			}
		})
	}
}
