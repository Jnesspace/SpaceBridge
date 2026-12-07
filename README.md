# SpaceBridge

SpaceBridge is an unofficial toolkit for migrating stacks, contexts, policies, integrations, and managed OpenTofu state between Spacelift accounts.

## Important: Read Before Using

Review the generated OpenTofu and each destination plan before applying. By default, SpaceBridge creates a bootstrap project and independently managed admin stacks for populated spaces.

### What to expect:

- **Review the output** - The generated code is a starting point. You'll likely need to modify it for your specific setup.

- **Spaces are created by default** - The bootstrap owns the selected space hierarchy. Reconcile existing destination spaces with their current IaC owner before applying.

- **VCS integration may differ** - Your destination account might use a different VCS setup (e.g., GitHub App instead of built-in GitHub). Use the `--config` flag to override VCS settings.

- **Blueprints require manual migration** - The Spacelift API doesn't expose blueprints for discovery. Copy these manually from the source account.

- **Secrets require manual entry** - Write-only values (secrets) cannot be read from the API. You'll need to fill these in manually.

### When SpaceBridge is most useful:

- **Exporting ClickOps to IaC** - If your Spacelift configuration was done through the UI (not infrastructure as code), SpaceBridge exports everything as OpenTofu code.

- **Account migrations** - Moving from one Spacelift account to another, including state migration.

- **Disaster recovery** - Creating a code-based backup of your Spacelift configuration.

## Features

- **Full Resource Discovery** - Discovers spaces, stacks, contexts, policies, and their relationships
- **OpenTofu Code Generation** - Generates Spacelift provider OpenTofu code from discovered resources
- **Safe State Migration** - Streams OpenTofu state directly between accounts (no local disk storage)
- **Space Filtering** - Migrate specific spaces and their children
- **Stack activation** - Disables destination stacks after creation and restores the source activation and autodeploy settings after migration.

## Installation

SpaceBridge builds with Go 1.27.4.

```bash
# Clone the repository
git clone https://github.com/jnesspace/spacebridge.git
cd spacebridge

# Build
go build -o bin/spacebridge ./cmd/spacebridge

# Or install directly
go install ./cmd/spacebridge
```

### Docker

The image runs a stripped, static SpaceBridge binary as a non-root user on Distroless Static (Debian 13).

```bash
docker build -t spacebridge:local .
docker run --rm spacebridge:local --help
```

To generate OpenTofu files from the source account, populate the `.env` file described below and mount an output directory. Running with your user and group IDs keeps the generated files writable on the host.

```bash
mkdir -p ./output
docker run --rm --env-file .env --user "$(id -u):$(id -g)" \
  -v "$PWD/output:/work" spacebridge:local generate --disabled -o /work
```

Review the output on the host, then follow the bootstrap deployment steps below.

## Configuration

SpaceBridge uses environment variables for authentication. Create a `.env` file or export these variables:

```bash
# Source Account (required for discovery and state download)
SOURCE_SPACELIFT_URL=https://your-source.app.spacelift.io
SOURCE_SPACELIFT_KEY_ID=your-api-key-id
SOURCE_SPACELIFT_SECRET_KEY=your-api-secret-key

# Destination Account (required for state upload and enabling stacks)
DESTINATION_SPACELIFT_URL=https://your-destination.app.spacelift.io
DESTINATION_SPACELIFT_KEY_ID=your-api-key-id
DESTINATION_SPACELIFT_SECRET_KEY=your-api-secret-key
```

OpenTofu reads its destination credentials from the provider environment. Load the destination settings above and run these exports in the same shell as OpenTofu.

```bash
export SPACELIFT_API_KEY_ENDPOINT="${DESTINATION_SPACELIFT_URL:?set the destination URL}"
export SPACELIFT_API_KEY_ID="${DESTINATION_SPACELIFT_KEY_ID:?set the destination key ID}"
export SPACELIFT_API_KEY_SECRET="${DESTINATION_SPACELIFT_SECRET_KEY:?set the destination secret}"
```

If you generated a configuration with an older version of SpaceBridge, regenerate `provider.tf` or remove its literal API credentials before sharing it. Rotate a key if you previously shared or committed it.

## Migration workflow

### 1. Generate into an empty directory

```bash
spacebridge generate --disabled -o ./migration

# Or use a saved manifest
spacebridge export -o manifest.json
spacebridge generate --disabled -m manifest.json -o ./migration-from-manifest
```

Use a fresh export of older manifests when you can. Early versions omitted vendor details. A stack without vendor or Terragrunt metadata is interpreted as Terraform.

| Generated path | What it owns |
| --- | --- |
| `bootstrap/` | The selected space hierarchy, the admin stacks, their role grants and the dependency wiring between them. `layout.json` lists each project's directory and upstream projects. |
| `spaces/<space>/` | One OpenTofu root and one managed-state admin stack per populated space. It owns the space's workload stacks, contexts, policies, integrations, and local attachments. |
| `links/<space>/` | A separate root and admin stack when a relationship crosses project boundaries. It consumes IDs from upstream space projects through Spacelift dependency references. |

The directory names use normalized source space IDs. All workload stacks in one space share that space’s admin state, regardless of how many stacks it contains. Separating cross-space attachments into links projects lets two spaces consume each other's resource IDs without creating a circular dependency between their admin stacks.

**Already using the single-state layout?** Generate with `--layout flat` to keep the original resource addresses in one OpenTofu root. Compare the output with your deployed configuration and continue using the existing backend and workspace. Switching an applied flat deployment to independently managed roots requires moving or importing the existing state first.

### 2. Prepare source state access

```bash
spacebridge state plan
spacebridge state enable-access       # Updates eligible blocked source stacks
spacebridge state plan
```

The plan groups stacks into ready, blocked, self-managed, and unsupported. Terraform and native OpenTofu stacks with Spacelift-managed state need external state access for download. For a filtered migration, pass `-s <source-space-id>` to each state command, including the dry run and migration below. Repeat for each selected descendant that contains eligible stacks.

### 3. Deploy the bootstrap

1. Review the generated directories. Publish the configuration tree to an existing destination Spacelift-managed repository, keeping the paths under `spaces/` and `links/` intact. Keep secret values, API credentials, saved plans, and state files out of the repository. [Creating and uploading to a Spacelift repo](https://docs.spacelift.io/concepts/repos/managing-repos)
2. Configure the destination provider credentials in the shell running the bootstrap. Choose and retain the bootstrap's state backend for subsequent changes.
3. Supply the bootstrap variables. For a repository with the generated tree at its root, put the following in `migration/bootstrap/admin.auto.tfvars`.

```hcl
admin_repository     = "migration-config"
space_admin_role_id  = "<destination-space-admin-role-id>"
space_reader_role_id = "<destination-space-reader-role-id>"
```

Use the destination's built-in Space admin role ID. Supply the Space reader role ID when links need access to a different upstream space. The admin repository uses `main`. The stack name prefix defaults to `spacebridge-admin`. Set `admin_prefix` to customize it. If you publish the generated tree under a subdirectory, set `project_root_prefix` to its repository-relative path, such as `migration`. These variables configure the generated admin stacks. The `--config` VCS override configures the **migrated workload stacks**.

```bash
tofu -chdir=migration/bootstrap init
tofu -chdir=migration/bootstrap plan -out=bootstrap.plan
tofu -chdir=migration/bootstrap apply bootstrap.plan
```

The bootstrap identity needs permission to create the destination spaces, admin stacks, role grants, and dependency wiring. Each child admin runs with the Space admin role in its own space. A links admin also receives reader access in its upstream spaces. Verify that destination space inheritance permits any shared contexts, policies, or integrations to attach to their consuming stacks.

### 4. Apply the space projects, then their links

For each `spaces/<space>/` that contains a `secrets.auto.tfvars.template`, read the variable names and set the corresponding sensitive `TF_VAR_<name>` environment variables on that destination admin stack. For example, the variable `secret_shared_TOKEN` is supplied as `TF_VAR_secret_shared_TOKEN`. Secret values belong to the admin stack that owns the context.

Trigger, review, and confirm tracked runs on the generated space admin stacks. Once the producing stacks have applied and exported their resource IDs, review and confirm runs on the dependent links admin stacks. `bootstrap/layout.json` identifies the producers for each project. A bootstrap apply alone creates the admin stacks. Their runs create the workload resources and attachments.

With `--disabled`, each space project defaults `migration_complete` to `false`. OpenTofu creates each workload stack with autodeploy off, then disables it using `spacelift_stack_activator`. A run can be triggered between those operations. Keep workload run triggers quiet during the initial applies and confirm the workload stacks are disabled before moving state.

### 5. Migrate state

```bash
spacebridge state migrate --dry-run
spacebridge state migrate
```

Review the destination matches in the dry run. The migration streams eligible states directly between the accounts and imports each into its destination stack.

### 6. Restore stack activation per space

After verifying the state for a space, set `TF_VAR_migration_complete=true` on that space's admin stack, or commit `migration_complete = true` in a `migration.auto.tfvars` file inside its `spaces/<space>/` project. Review and confirm a tracked run for that space. Keep the setting for subsequent applies. This restores the source activation and autodeploy settings, including stacks that were already disabled.

Trigger a proposed run on representative migrated workload stacks and check the plan against the expected infrastructure.

### Deploying a flat layout

Use these steps for a configuration generated with `--layout flat`. The output directory itself is the OpenTofu root. It contains `main.tf`, `provider.tf`, `variables.tf`, and `secrets.auto.tfvars.template`.

```bash
spacebridge generate --layout flat --disabled -o ./flat
# For an existing deployment, use its backend, workspace, and local configuration.
# Supply write-only variables using TF_VAR_... or a private secrets.auto.tfvars.
tofu -chdir=flat init
tofu -chdir=flat plan -out=migration.plan
tofu -chdir=flat apply migration.plan
spacebridge state migrate --dry-run
spacebridge state migrate
```

After state verification, set `migration_complete = true` in `flat/migration.auto.tfvars` and review and apply the new flat plan.

## Commands Reference

### Discovery Commands

```bash
# Discover all resources
spacebridge discover all

# Discover specific resource types
spacebridge discover spaces
spacebridge discover stacks
spacebridge discover contexts
spacebridge discover policies

# Export to manifest file
spacebridge export -o manifest.json
```

### Generate Command

```bash
spacebridge generate [flags]

Flags:
  -o, --output string     Output directory (default "./generated")
      --layout string     Output layout: spaces (default) or flat
  -m, --manifest string   Input manifest file (optional)
  -d, --disabled          Disable stacks after creation until migration is complete
  -s, --space string      Only include resources from this space
  -c, --config string     Migration config YAML file for VCS overrides
```

## VCS Integration Override

If your destination account uses a different VCS integration (e.g., GitHub App instead of built-in GitHub), create a config file:

```yaml
# spacebridge.yaml
destination:
  vcs:
    github_enterprise:
      id: "your-github-app-id"
      namespace: "YourOrg"
```

Then generate with the config:

```bash
spacebridge generate -o ./tofu/ -c spacebridge.yaml
```

This adds the VCS block to all generated stacks:

```hcl
resource "spacelift_stack" "example" {
  name       = "example"
  repository = "my-repo"
  branch     = "main"

  github_enterprise {
    id        = "your-github-app-id"
    namespace = "YourOrg"
  }
  # ...
}
```

### Supported VCS integrations:

| Config Key | Use Case |
|------------|----------|
| `github_enterprise` | GitHub App (custom integration) |
| `gitlab` | GitLab (self-hosted or custom) |
| `bitbucket_datacenter` | Bitbucket Data Center |
| `bitbucket_cloud` | Bitbucket Cloud |
| `azure_devops` | Azure DevOps |

See `spacebridge.example.yaml` for a complete example.

### State Commands

```bash
# Show migration plan
spacebridge state plan [-s space-id]

# Enable external state access on source stacks
spacebridge state enable-access [-s space-id]

# Migrate state from source to destination
spacebridge state migrate [--dry-run] [-s space-id]
```

### Stacks Commands

```bash
# Directly enable all disabled destination stacks in scope
spacebridge stacks enable [--dry-run] [-s space-id]
```

This command changes stacks directly, including those disabled before migration. For stacks managed by generated OpenTofu, use the `migration_complete` setting to restore the source configuration durably.

### Global Flags

```bash
-v, --verbose   Enable verbose output (shows auth details, API calls)
```

## Space Filtering

Use `-s, --space` on `generate`, the state commands, or `stacks enable`:

```bash
# List available spaces
spacebridge discover spaces

# Migrate only a specific space
spacebridge generate -o ./Tofu/ --disabled -s example-space-id
spacebridge state enable-access -s example-space-id
spacebridge state migrate -s example-space-id
```

`generate --space` includes stacks from the selected space and its descendants. It also includes their attached contexts, policies, and cloud integrations, along with the parent spaces needed to recreate the hierarchy. The state commands and `stacks enable` filter by the exact space.

When a selected stack depends on a stack outside the export, the consuming project looks up its existing destination stack by slug. If the destination slug differs, update the value in the `external_dependency` map in the consuming project's `inputs.tf` before planning. Grant the consuming admin read access to that external stack. In the flat layout the lookup lives in `main.tf`. Dependencies between exported stacks use local resource references or the generated cross-space links.

## State Migration Details

### Spacelift-Managed State (`manage_state = true`)

SpaceBridge handles this automatically:
1. Gets pre-signed download URL from source
2. Gets pre-signed upload URL from destination
3. Streams state directly (no disk storage)
4. Triggers state import on destination

### Self-Managed State (`manage_state = false`)

For stacks using external backends (S3, GCS, etc.):
- No migration needed if using the same backend
- The destination stack will read from the existing backend
- Ensure destination account has access to the backend

### Non-OpenTofu Stacks

SpaceBridge generates configuration for all seven stack vendors. Single-file state migration supports Terraform and native OpenTofu. Native Terragrunt uses separate state handling and its API does not support single-file state import. Ansible, Kubernetes, Pulumi, and CloudFormation stacks are also skipped.

## Handling secrets

Write-only context values are omitted by the source API. Each space admin project that needs these values includes matching variable declarations and a `secrets.auto.tfvars.template`. Supply the values to the owning admin stack as sensitive environment variables before its first apply. With a flat layout, supply all values to that root.

## Troubleshooting

### "External state access disabled"

Run `spacebridge state enable-access` to enable it via API, or manually enable in Spacelift UI:
Stack Settings > Backend > Enable "External State Access"

### "Stack not found in destination"

Confirm the destination space admin runs have applied and created the workload stacks. In a flat layout, confirm the flat root has applied.

### "Destination configuration error"

Set the `DESTINATION_*` environment variables. These are required for `state migrate` and `stacks enable`.

### Secrets not migrating

Supply each write-only value on the admin stack that owns its context, using the variable names in that project's template.
