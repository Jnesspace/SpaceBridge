package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
)

// Run the real CLI in a subprocess so it reads account configuration, routes
// Cobra flags, and returns its normal output and exit status.
func TestStateMigrateCLIProcess(t *testing.T) {
	if len(os.Args) < 4 || os.Args[2] != "--" {
		return
	}
	os.Args = append(os.Args[:1], os.Args[3:]...)
	main()
}

func TestStateMigrateCLI(t *testing.T) {
	const terraform = "StackConfigVendorTerraform"
	stack := func(id, name, vendor string, managed, access bool) map[string]any {
		config := map[string]any{"__typename": vendor}
		if vendor == terraform {
			config["externalStateAccessEnabled"] = access
		}
		return map[string]any{
			"id": id, "name": name, "space": "root", "managesStateFile": managed,
			"vendorConfig": config,
		}
	}
	eligible := stack("from-example", "Example", terraform, true, true)
	blocked := stack("from-blocked", "Blocked example", terraform, true, false)
	other := stack("from-other", "Second example", terraform, true, true)
	target := stack("to-example", "Example", terraform, true, false)
	transfer := []string{"source/download-url", "destination/upload-url", "source/download", "destination/upload", "destination/lock", "destination/import", "destination/unlock"}

	for _, tc := range []struct {
		name        string
		source      []map[string]any
		destination []map[string]any
		wantError   string
	}{
		{"eligible", []map[string]any{eligible, blocked}, []map[string]any{target}, ""},
		{"duplicate_source", []map[string]any{eligible, stack("from-duplicate", "Example", terraform, true, true)}, []map[string]any{target}, "ambiguous state migration"},
		{"duplicate_destination", []map[string]any{eligible}, []map[string]any{target, stack("to-duplicate", "Example", terraform, true, true)}, "ambiguous state migration"},
		{"unmanaged_destination", []map[string]any{eligible, other}, []map[string]any{target, stack("to-other", "Second example", terraform, false, false)}, "cannot receive managed Terraform state"},
		{"non_state_destination", []map[string]any{eligible, other}, []map[string]any{target, stack("to-other", "Second example", "StackConfigVendorKubernetes", true, false)}, "cannot receive managed Terraform state"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, dryRun := range []bool{true, false} {
				t.Run(fmt.Sprintf("dry_run_%t", dryRun), func(t *testing.T) {
					var mu sync.Mutex
					var events []string
					record := func(event string) {
						mu.Lock()
						defer mu.Unlock()
						events = append(events, event)
					}

					src := newMigrationServer(t, "source", tc.source, record)
					dst := newMigrationServer(t, "destination", tc.destination, record)
					args := []string{"-test.run=^TestStateMigrateCLIProcess$", "--", "state", "migrate"}
					if dryRun {
						args = append(args, "--dry-run")
					}
					cmd := exec.Command(os.Args[0], args...)
					cmd.Dir = t.TempDir()
					cmd.Env = append(os.Environ(),
						"SOURCE_SPACELIFT_URL="+src.URL, "SOURCE_SPACELIFT_KEY_ID=fixture", "SOURCE_SPACELIFT_SECRET_KEY=fixture",
						"DESTINATION_SPACELIFT_URL="+dst.URL, "DESTINATION_SPACELIFT_KEY_ID=fixture", "DESTINATION_SPACELIFT_SECRET_KEY=fixture")
					output, err := cmd.CombinedOutput()
					if (err != nil) != (tc.wantError != "") || !strings.Contains(string(output), tc.wantError) {
						t.Errorf("exit error %v, output:\n%s", err, output)
					}
					if tc.wantError == "" {
						for _, want := range []string{"WILL MIGRATE (1 stacks)", "• Example", "NO EXTERNAL ACCESS (1 stacks)", "• Blocked example"} {
							if !strings.Contains(string(output), want) {
								t.Errorf("missing %q in output:\n%s", want, output)
							}
						}
					}
					want := []string{"source/discover", "destination/discover"}
					if !dryRun && tc.wantError == "" {
						want = append(want, transfer...)
					}
					mu.Lock()
					defer mu.Unlock()
					if !slices.Equal(events, want) {
						t.Errorf("operations = %v, want %v", events, want)
					}
				})
			}
		})
	}
}

func newMigrationServer(t *testing.T, account string, stacks []map[string]any, record func(string)) *httptest.Server {
	t.Helper()
	const state = "{\"version\":4,\"serial\":7,\"resources\":[]}\n"
	mux := http.NewServeMux()
	mux.HandleFunc("/download", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Errorf("unexpected %s request for %s", r.Method, r.URL.Path)
		}
		record(account + "/download")
		io.WriteString(w, state)
	})
	mux.HandleFunc("/upload", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PUT" {
			t.Errorf("unexpected %s request for %s", r.Method, r.URL.Path)
		}
		record(account + "/upload")
		data, err := io.ReadAll(r.Body)
		if err != nil || string(data) != state {
			t.Errorf("uploaded state = %q, read error %v", data, err)
		}
	})
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			t.Errorf("unexpected %s request for %s", r.Method, r.URL.Path)
		}
		var req struct {
			Query     string
			Variables map[string]string
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		var data any
		switch {
		case strings.Contains(req.Query, "apiKeyUser("):
			data = map[string]any{"apiKeyUser": map[string]string{"jwt": "fixture-session"}}
		case strings.Contains(req.Query, "stacks{"):
			record(account + "/discover")
			data = map[string]any{"stacks": stacks}
		case strings.Contains(req.Query, "stateDownloadUrl("):
			record(account + "/download-url")
			if req.Variables["stackId"] != "from-example" {
				t.Errorf("wrong download stack: %v", req.Variables)
			}
			data = map[string]any{"stateDownloadUrl": map[string]string{"url": "http://" + r.Host + "/download"}}
		case strings.Contains(req.Query, "stateUploadUrl"):
			record(account + "/upload-url")
			data = map[string]any{"stateUploadUrl": map[string]string{"url": "http://" + r.Host + "/upload", "objectId": "fixture-object"}}
		case strings.Contains(req.Query, "stackLock("), strings.Contains(req.Query, "stackUnlock("):
			field := "stackLock"
			if strings.Contains(req.Query, "stackUnlock(") {
				field = "stackUnlock"
			}
			record(account + "/" + strings.ToLower(strings.TrimPrefix(field, "stack")))
			if req.Variables["id"] != "to-example" {
				t.Errorf("wrong lock/unlock target: %v", req.Variables)
			}
			data = map[string]any{field: map[string]string{"id": "to-example"}}
		case strings.Contains(req.Query, "stackManagedStateImport("):
			record(account + "/import")
			if req.Variables["stackId"] != "to-example" || req.Variables["state"] != "fixture-object" {
				t.Errorf("wrong import target or object: %v", req.Variables)
			}
			data = map[string]bool{"stackManagedStateImport": true}
		default:
			t.Errorf("unexpected GraphQL operation: %s", req.Query)
			http.Error(w, "unexpected operation", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"data": data})
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}
