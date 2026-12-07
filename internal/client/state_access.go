package client

import (
	"context"
	"fmt"

	"github.com/jnesspace/spacebridge/internal/models"
)

// stackUpdate replaces some settings, including labels, worker pool, space and VCS
// integration. Read their current values immediately before changing state access.
const stateAccessQuery = `query StateAccessSettings($id: ID!) {
	stack(id: $id) {
		name branch repository namespace repositoryURL provider space
		description labels projectRoot gitSparseCheckoutPaths additionalProjectGlobs
		runnerImage enableSensitiveOutputUpload managesStateFile vcsDetached
		workerPool { id }
		vcsIntegration { id isDefault }
		vendorConfig {
			__typename
			... on StackConfigVendorTerraform { version workspace externalStateAccessEnabled }
			... on StackConfigVendorOpenTofu { externalStateAccessEnabled }
		}
	}
}`

type stackUpdateSettings struct {
	Name                        string   `json:"name"`
	Branch                      string   `json:"branch"`
	Repository                  string   `json:"repository"`
	Namespace                   string   `json:"namespace"`
	RepositoryURL               *string  `json:"repositoryURL"`
	Provider                    string   `json:"provider"`
	Space                       string   `json:"space"`
	Description                 *string  `json:"description"`
	Labels                      []string `json:"labels"`
	ProjectRoot                 *string  `json:"projectRoot"`
	GitSparseCheckoutPaths      []string `json:"gitSparseCheckoutPaths"`
	AdditionalProjectGlobs      []string `json:"additionalProjectGlobs"`
	RunnerImage                 *string  `json:"runnerImage"`
	EnableSensitiveOutputUpload bool     `json:"enableSensitiveOutputUpload"`
}

func (c *Client) EnableExternalStateAccess(ctx context.Context, stack models.Stack) error {
	if !stack.SupportsStateMigration() {
		return fmt.Errorf("the %s vendor has no external state access setting", stack.VendorType)
	}

	var current struct {
		Stack *struct {
			stackUpdateSettings
			ManagesStateFile bool
			VCSDetached      bool
			WorkerPool       *struct{ ID string }
			VCSIntegration   *struct {
				ID        string
				IsDefault bool
			}
			VendorConfig struct {
				Type                       string `json:"__typename"`
				Version, Workspace         *string
				ExternalStateAccessEnabled bool
			}
		}
	}
	vars := map[string]interface{}{"id": stack.ID}
	if err := c.rawRequest(ctx, stateAccessQuery, vars, &current); err != nil {
		return fmt.Errorf("reading current stack settings: %w", err)
	}
	s := current.Stack
	if s == nil || !s.ManagesStateFile || s.VendorConfig.Type != stack.VendorType {
		return fmt.Errorf("stack no longer matches the discovered managed-state stack")
	}
	if s.VendorConfig.ExternalStateAccessEnabled {
		return nil
	}
	if s.VCSDetached {
		return fmt.Errorf("reconnect the detached VCS integration before updating stack settings")
	}

	vendor := "opentofu"
	settings := map[string]interface{}{"externalStateAccessEnabled": true}
	if stack.VendorType == "StackConfigVendorTerraform" {
		vendor = "terraform"
		settings["version"] = s.VendorConfig.Version
		settings["workspace"] = s.VendorConfig.Workspace
	}
	input := struct {
		stackUpdateSettings
		VendorConfig     map[string]interface{} `json:"vendorConfig"`
		WorkerPool       string                 `json:"workerPool,omitempty"`
		VCSIntegrationID string                 `json:"vcsIntegrationId,omitempty"`
	}{stackUpdateSettings: s.stackUpdateSettings, VendorConfig: map[string]interface{}{vendor: settings}}
	if s.WorkerPool != nil {
		input.WorkerPool = s.WorkerPool.ID
	}
	if s.VCSIntegration != nil && !s.VCSIntegration.IsDefault {
		input.VCSIntegrationID = s.VCSIntegration.ID
	}
	vars["input"] = input
	const mutation = `mutation EnableExternalState($id: ID!, $input: StackInput!) {
		stackUpdate(id: $id, input: $input) {
			vendorConfig {
				... on StackConfigVendorTerraform { externalStateAccessEnabled }
				... on StackConfigVendorOpenTofu { externalStateAccessEnabled }
			}
		}
	}`
	var result struct {
		StackUpdate struct {
			VendorConfig struct{ ExternalStateAccessEnabled bool }
		}
	}
	if err := c.rawRequest(ctx, mutation, vars, &result); err != nil {
		return fmt.Errorf("enabling external state access: %w", err)
	}
	if !result.StackUpdate.VendorConfig.ExternalStateAccessEnabled {
		return fmt.Errorf("Spacelift did not confirm external state access")
	}
	return nil
}
