package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/jnesspace/spacebridge/internal/discovery"
	"github.com/jnesspace/spacebridge/internal/generator"
	"github.com/jnesspace/spacebridge/pkg/config"
)

var (
	generateDir     string
	generateLayout  string
	manifestInput   string
	disableStacks   bool
	filterSpace     string
	migrationConfig string
)

// newGenerateCmd creates the generate command.
func newGenerateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "generate",
		Short: "Generate Tofu code from discovered resources",
		Long: `Generate Tofu code using the Spacelift provider from a manifest file
or directly from the source Spacelift account.

The default spaces layout creates a bootstrap project and an independent admin
stack project for each space with exported resources. Separate links projects manage cross-space relationships.
Use --layout flat to generate a single OpenTofu project.

Examples:
  # Generate per-space projects with stacks disabled during migration
  spacebridge generate -o ./tofu/ --disabled

  # Generate a single project from a saved manifest
  spacebridge generate -m manifest.json -o ./tofu/ --layout flat

  # Generate with VCS override (e.g., use GitHub App instead of built-in)
  spacebridge generate -o ./tofu/ -c spacebridge.yaml`,
		RunE: runGenerate,
	}
	cmd.Flags().StringVarP(&generateDir, "output", "o", "./generated", "Output directory for Tofu files")
	cmd.Flags().StringVar(&generateLayout, "layout", "spaces", "Output layout: spaces (per-space admin stacks) or flat (one project)")
	cmd.Flags().StringVarP(&manifestInput, "manifest", "m", "", "Input manifest file (optional, discovers fresh if not provided)")
	cmd.Flags().BoolVarP(&disableStacks, "disabled", "d", false, "Disable stacks after creation until migration is complete")
	cmd.Flags().StringVarP(&filterSpace, "space", "s", "", "Only include resources from this space (and its children)")
	cmd.Flags().StringVarP(&migrationConfig, "config", "c", "", "Migration config YAML file for VCS overrides")
	return cmd
}

// runGenerate generates Tofu code from a manifest.
func runGenerate(cmd *cobra.Command, args []string) error {
	if generateLayout != "spaces" && generateLayout != "flat" {
		return fmt.Errorf("unknown layout %q: choose spaces or flat", generateLayout)
	}

	var manifest *discovery.Manifest

	if manifestInput != "" {
		// Load from file
		fmt.Printf("Loading manifest from: %s\n", manifestInput)
		data, err := os.ReadFile(manifestInput)
		if err != nil {
			return fmt.Errorf("failed to read manifest file: %w", err)
		}

		manifest = &discovery.Manifest{}
		if err := json.Unmarshal(data, manifest); err != nil {
			return fmt.Errorf("failed to parse manifest file: %w", err)
		}
	} else {
		// Discover fresh
		svc, err := createDiscoveryService()
		if err != nil {
			return err
		}

		ctx := context.Background()
		fmt.Println("Discovering resources for code generation...")

		manifest, err = svc.DiscoverAll(ctx)
		if err != nil {
			return fmt.Errorf("failed to discover resources: %w", err)
		}
	}

	// Apply space filter if specified
	if filterSpace != "" {
		fmt.Printf("Filtering to space: %s (and children)\n", filterSpace)
		var err error
		manifest, err = filterManifestBySpace(manifest, filterSpace)
		if err != nil {
			return err
		}
	}

	secretCount := manifest.SecretsCount()

	// Generate Tofu code
	fmt.Printf("\nGenerating Tofu code to: %s\n", generateDir)
	gen := generator.New(manifest, generateDir).WithSafeMode(disableStacks)

	// Load migration config if provided
	if migrationConfig != "" {
		fmt.Printf("Loading migration config from: %s\n", migrationConfig)
		migCfg, err := config.LoadMigrationConfig(migrationConfig)
		if err != nil {
			return fmt.Errorf("failed to load migration config: %w", err)
		}
		if err := migCfg.Validate(); err != nil {
			return fmt.Errorf("invalid migration config: %w", err)
		}
		gen.WithMigrationConfig(migCfg)
		if migCfg.Destination.VCS.HasVCSOverride() {
			fmt.Println("VCS override configured - stacks will use custom VCS integration")
		}
	}

	generate := gen.Generate
	if generateLayout == "flat" {
		generate = gen.GenerateFlat
	}
	if err := generate(); err != nil {
		return fmt.Errorf("failed to generate Tofu code: %w", err)
	}

	// Count stacks that have managed state and need external state access.
	managedStateCount := 0
	needsAccessCount := 0
	var needsAccessStacks []string
	for _, stack := range manifest.Stacks {
		if stack.ManagesStateFile && stack.SupportsStateMigration() {
			managedStateCount++
			if !stack.ExternalStateAccessEnabled {
				needsAccessCount++
				needsAccessStacks = append(needsAccessStacks, stack.Name)
			}
		}
	}

	// Print summary
	fmt.Println("\n✓ Tofu code generated successfully!")
	fmt.Println("\nGenerated resources:")
	// Count non-root spaces (root is not generated as a resource)
	nonRootSpaces := 0
	for _, space := range manifest.Spaces {
		if space.ID != "root" {
			nonRootSpaces++
		}
	}
	fmt.Printf("  - Spaces:             %d\n", nonRootSpaces)
	fmt.Printf("  - Contexts:           %d\n", len(manifest.Contexts))
	fmt.Printf("  - Policies:           %d\n", len(manifest.Policies))
	fmt.Printf("  - Stacks:             %d\n", len(manifest.Stacks))
	fmt.Printf("  - AWS Integrations:   %d\n", len(manifest.AWSIntegrations))
	fmt.Printf("  - Azure Integrations: %d\n", len(manifest.AzureIntegrations))

	if disableStacks {
		fmt.Println("\n🔒 Safe migration mode enabled:")
		fmt.Println("   - With migration_complete = false (the default), autodeploy is off.")
		fmt.Println("   - OpenTofu disables each stack after creating it. Wait for the apply to finish before migrating state.")
		fmt.Printf("   - %d stacks with Spacelift-managed state can be migrated\n", managedStateCount)

		if needsAccessCount > 0 {
			fmt.Printf("\n⚠️  %d stacks need external state access enabled before migration:\n", needsAccessCount)
			for _, name := range needsAccessStacks {
				fmt.Printf("   - %s\n", name)
			}
			fmt.Println("   Run: spacebridge state enable-access")
		} else if managedStateCount > 0 {
			fmt.Println("\n✓ All managed-state stacks already have external state access enabled")
		}
	}

	if secretCount > 0 {
		fmt.Printf("\n⚠️  %d secret values require manual entry.\n", secretCount)
		if generateLayout == "spaces" {
			fmt.Println("   Set a write-only TF_VAR_<name> environment variable on the owning admin stack for each entry in its secrets.auto.tfvars.template.")
		} else {
			fmt.Println("   Copy secrets.auto.tfvars.template to secrets.auto.tfvars and fill in the values.")
		}
	}

	fmt.Println("\nNext steps:")
	if generateLayout == "spaces" {
		fmt.Printf("  Review the projects in %s and commit the generated configuration to the destination admin repository.\n", generateDir)
		fmt.Println("  Set the destination repository and role IDs in bootstrap/, then run tofu init, tofu plan, and tofu apply there.")
		fmt.Println("  Apply the space admin stacks, then apply their dependent links projects.")
	} else {
		fmt.Printf("  Review the generated project in %s.\n", generateDir)
		fmt.Println("  Run tofu init, tofu plan, and tofu apply there to create the destination resources.")
	}
	if disableStacks && len(manifest.Stacks) > 0 {
		if managedStateCount > 0 {
			fmt.Println("  Run spacebridge state plan and preview with spacebridge state migrate --dry-run before migrating.")
		}
		if generateLayout == "spaces" {
			fmt.Println("  After migration, set TF_VAR_migration_complete=true on each affected space admin stack and apply it.")
		} else {
			fmt.Println("  After migration, set migration_complete = true in migration.auto.tfvars and apply the project.")
		}
	}

	return nil
}

// filterManifestBySpace selects the subtree's resources, the resources attached to its
// stacks, and the space hierarchy needed to place those resources in the destination.
func filterManifestBySpace(manifest *discovery.Manifest, spaceID string) (*discovery.Manifest, error) {
	if spaceID == "" {
		return manifest, nil
	}

	// Older manifests omit the space ID for root-owned resources.
	ownerSpace := func(id string) string {
		if id == "" {
			return "root"
		}
		return id
	}
	parents := make(map[string]string)
	children := make(map[string][]string)
	for _, space := range manifest.Spaces {
		if space.ID == "root" {
			continue
		}
		parent := "root"
		if space.ParentSpace != nil && *space.ParentSpace != "" {
			parent = *space.ParentSpace
		}
		parents[space.ID] = parent
		children[parent] = append(children[parent], space.ID)
	}
	if _, ok := parents[spaceID]; !ok && spaceID != "root" {
		return nil, fmt.Errorf("space %q not found in manifest", spaceID)
	}

	subtree := map[string]bool{spaceID: true}
	queue := []string{spaceID}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		for _, child := range children[id] {
			if !subtree[child] {
				subtree[child] = true
				queue = append(queue, child)
			}
		}
	}

	filtered := &discovery.Manifest{SourceURL: manifest.SourceURL}
	type reference struct{ kind, id string }
	attached := make(map[reference]bool)
	for _, stack := range manifest.Stacks {
		if !subtree[ownerSpace(stack.Space)] {
			continue
		}
		filtered.Stacks = append(filtered.Stacks, stack)
		for _, a := range stack.AttachedContexts {
			attached[reference{"context", a.ContextID}] = true
		}
		for _, a := range stack.AttachedPolicies {
			attached[reference{"policy", a.PolicyID}] = true
		}
		for _, a := range stack.AttachedAWSIntegrations {
			attached[reference{"AWS integration", a.IntegrationID}] = true
		}
		for _, a := range stack.AttachedAzureIntegrations {
			attached[reference{"Azure integration", a.IntegrationID}] = true
		}
	}

	requiredSpaces := make(map[string]bool)
	for id := range subtree {
		requiredSpaces[id] = true
	}
	include := func(kind, id, space string) bool {
		space = ownerSpace(space)
		ref := reference{kind, id}
		if !subtree[space] && !attached[ref] {
			return false
		}
		delete(attached, ref)
		requiredSpaces[space] = true
		return true
	}
	for _, ctx := range manifest.Contexts {
		if include("context", ctx.ID, ctx.Space) {
			filtered.Contexts = append(filtered.Contexts, ctx)
		}
	}
	for _, policy := range manifest.Policies {
		if include("policy", policy.ID, policy.Space) {
			filtered.Policies = append(filtered.Policies, policy)
		}
	}
	for _, aws := range manifest.AWSIntegrations {
		if include("AWS integration", aws.ID, aws.Space) {
			filtered.AWSIntegrations = append(filtered.AWSIntegrations, aws)
		}
	}
	for _, azure := range manifest.AzureIntegrations {
		if include("Azure integration", azure.ID, azure.Space) {
			filtered.AzureIntegrations = append(filtered.AzureIntegrations, azure)
		}
	}
	if len(attached) > 0 {
		var missing []string
		for ref := range attached {
			missing = append(missing, fmt.Sprintf("%s %q", ref.kind, ref.id))
		}
		sort.Strings(missing)
		return nil, fmt.Errorf("manifest is missing resources attached to selected stacks: %s", strings.Join(missing, ", "))
	}

	// Add ancestors only after resource selection. Their siblings and other
	// resources are outside the requested subtree.
	hierarchy := map[string]bool{"root": true}
	for id := range requiredSpaces {
		path := make(map[string]bool)
		for !hierarchy[id] {
			if path[id] {
				return nil, fmt.Errorf("cycle in manifest space hierarchy at %q", id)
			}
			parent, ok := parents[id]
			if !ok {
				return nil, fmt.Errorf("manifest is missing required space %q", id)
			}
			path[id] = true
			id = parent
		}
		for ancestor := range path {
			hierarchy[ancestor] = true
		}
	}
	for _, space := range manifest.Spaces {
		if hierarchy[space.ID] {
			filtered.Spaces = append(filtered.Spaces, space)
		}
	}
	return filtered, nil
}
