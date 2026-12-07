package generator

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/jnesspace/spacebridge/internal/discovery"
	"github.com/jnesspace/spacebridge/internal/models"
)

// Each project is an independent OpenTofu root with its own managed state.
// Relationship projects consume IDs from space projects, keeping the admin
// dependency graph acyclic even when two spaces attach each other's resources.
type adminProject struct {
	Space    string   `json:"space"`
	Path     string   `json:"project_root"`
	Sources  []string `json:"sources"`
	outputs  map[string]bool
	external map[string]bool
	contexts []models.Context
}

type adminLayout struct {
	Projects map[string]*adminProject `json:"projects"`
	owners   map[string]string        // resource address -> project key
	blocks   map[string][]string      // resource blocks grouped by project file
	files    map[string]string
}

func spaceKey(space string) string {
	if space == "" {
		return "root"
	}
	return space
}

func (l *adminLayout) project(space string, links bool) string {
	space = spaceKey(space)
	dir, prefix := "spaces", "space_"
	if links {
		dir, prefix = "links", "links_"
	}
	label := strings.ToLower(sanitizeResourceName(space))
	key := prefix + label
	if l.Projects[key] == nil {
		l.Projects[key] = &adminProject{Space: space, Path: dir + "/" + label, Sources: []string{}, outputs: map[string]bool{}, external: map[string]bool{}}
	}
	return key
}

func indexLayout(m *discovery.Manifest) (*adminLayout, error) {
	l := &adminLayout{Projects: map[string]*adminProject{}, owners: map[string]string{}, blocks: map[string][]string{}, files: map[string]string{}}
	parents := map[string]string{"root": ""}
	for _, s := range m.Spaces {
		if s.ID == "" {
			return nil, fmt.Errorf("space has an empty ID")
		}
		if s.ID == "root" {
			continue
		}
		if _, exists := parents[s.ID]; exists {
			return nil, fmt.Errorf("duplicate space %q", s.ID)
		}
		parent := "root"
		if s.ParentSpace != nil {
			parent = spaceKey(*s.ParentSpace)
		}
		parents[s.ID] = parent
	}
	validated := map[string]bool{"root": true}
	labels := make(map[string]string, len(parents))
	for id := range parents {
		seen := map[string]bool{}
		for node := id; !validated[node]; {
			if seen[node] {
				return nil, fmt.Errorf("cycle in space hierarchy at %q", node)
			}
			seen[node] = true
			parent, ok := parents[node]
			if !ok {
				return nil, fmt.Errorf("unknown parent space %q", node)
			}
			node = parent
		}
		for node := range seen {
			validated[node] = true
		}
		label := strings.ToLower(sanitizeResourceName(id))
		if prev, ok := labels[label]; ok {
			return nil, fmt.Errorf("space IDs %q and %q collide at %q", prev, id, label)
		}
		labels[label] = id
	}
	add := func(kind, id, space string) error {
		if _, ok := parents[spaceKey(space)]; !ok {
			return fmt.Errorf("%s %q references unknown space %q", kind, id, space)
		}
		address := kind + "." + sanitizeResourceName(id)
		if _, exists := l.owners[address]; exists || id == "" {
			return fmt.Errorf("empty or duplicate resource address %q", address)
		}
		l.owners[address] = l.project(space, false)
		return nil
	}
	for _, s := range m.Stacks {
		if err := add("spacelift_stack", s.ID, s.Space); err != nil {
			return nil, err
		}
	}
	for _, c := range m.Contexts {
		if err := add("spacelift_context", c.ID, c.Space); err != nil {
			return nil, err
		}
		p := l.Projects[l.project(c.Space, false)]
		p.contexts = append(p.contexts, c)
	}
	for _, p := range m.Policies {
		if err := add("spacelift_policy", p.ID, p.Space); err != nil {
			return nil, err
		}
	}
	for _, a := range m.AWSIntegrations {
		if err := add("spacelift_aws_integration", a.ID, a.Space); err != nil {
			return nil, err
		}
	}
	for _, a := range m.AzureIntegrations {
		if err := add("spacelift_azure_integration", a.ID, a.Space); err != nil {
			return nil, err
		}
	}
	return l, nil
}

type idReference struct {
	attr     string
	address  string
	external string
	span     hcl.Range
}

// Only rewrite an attribute whose entire expression is a resource ID. Strings,
// hooks, policy bodies and interpolation inside customer content stay intact.
func idReferences(block *hclsyntax.Block) []idReference {
	var refs []idReference
	for key, attr := range block.Body.Attributes {
		direct, ok := attr.Expr.(*hclsyntax.ScopeTraversalExpr)
		if !ok {
			continue
		}
		t := direct.Traversal
		if len(t) == 5 && t.RootName() == "data" {
			kind, k := t[1].(hcl.TraverseAttr)
			name, n := t[2].(hcl.TraverseAttr)
			idx, i := t[3].(hcl.TraverseIndex)
			if k && n && i && kind.Name == "spacelift_stack" && name.Name == "external_dependency" {
				refs = append(refs, idReference{attr: key, external: idx.Key.AsString()})
			}
		}
		if len(t) != 3 || !strings.HasPrefix(t.RootName(), "spacelift_") {
			continue
		}
		name, n := t[1].(hcl.TraverseAttr)
		prop, p := t[2].(hcl.TraverseAttr)
		if n && p && prop.Name == "id" {
			refs = append(refs, idReference{attr: key, address: t.RootName() + "." + name.Name, span: attr.Expr.Range()})
		}
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].span.Start.Byte > refs[j].span.Start.Byte })
	return refs
}

func (l *adminLayout) place(block *hclsyntax.Block, source string) error {
	kind, label := block.Labels[0], block.Labels[1]
	address := kind + "." + label
	span := block.Range()
	content := source[span.Start.Byte:span.End.Byte]
	if kind == "spacelift_space" {
		l.files["bootstrap/space_"+label+".tf"] = content + "\n"
		return nil
	}
	if kind == "spacelift_role" && label == "space_admin" {
		// The destination's existing Space admin role is a bootstrap input.
		return nil
	}
	refs := idReferences(block)
	anchor := address
	if l.owners[anchor] == "" {
		for _, ref := range refs {
			if ref.attr == "stack_id" {
				anchor = ref.address
				break
			}
			if ref.attr == "context_id" {
				anchor = ref.address
			}
		}
	}
	owner := l.owners[anchor]
	if owner == "" {
		return fmt.Errorf("cannot determine owner of %s", address)
	}
	space := l.Projects[owner].Space
	for _, ref := range refs {
		if upstream := l.owners[ref.address]; upstream != "" && upstream != owner {
			owner = l.project(space, true)
			break
		}
	}
	project := l.Projects[owner]
	for _, ref := range refs {
		if ref.external != "" {
			project.external[ref.external] = true
			continue
		}
		var expr string
		switch {
		case strings.HasPrefix(ref.address, "spacelift_space."):
			expr = "var.space_id"
		case ref.address == "spacelift_role.space_admin":
			expr = "var.space_admin_role_id"
		default:
			upstream := l.owners[ref.address]
			if upstream == "" {
				return fmt.Errorf("%s references missing %s", address, ref.address)
			}
			if upstream == owner {
				continue
			}
			if !slices.Contains(project.Sources, upstream) {
				project.Sources = append(project.Sources, upstream)
			}
			l.Projects[upstream].outputs[ref.address] = true
			expr = fmt.Sprintf("var.ids_%s[%q]", upstream, ref.address)
		}
		start, end := ref.span.Start.Byte-span.Start.Byte, ref.span.End.Byte-span.Start.Byte
		content = content[:start] + expr + content[end:]
	}
	// Keep a stack and its local attachments together; likewise for a context's configuration.
	file := strings.ReplaceAll(strings.TrimPrefix(anchor, "spacelift_"), ".", "_")
	path := project.Path + "/" + file + ".tf"
	l.blocks[path] = append(l.blocks[path], content)
	return nil
}

// Generate writes a new multi-admin deployment. The bootstrap manages spaces and
// the admin stacks themselves. Each space project owns its customer's resources.
func (g *Generator) Generate() error {
	l, err := indexLayout(g.manifest)
	if err != nil {
		return err
	}
	main, err := g.generateMain()
	if err != nil {
		return err
	}
	file, diags := hclsyntax.ParseConfig([]byte(main), "generated resources", hcl.InitialPos)
	if diags.HasErrors() {
		return fmt.Errorf("invalid generated configuration: %s", diags.Error())
	}
	seen := map[string]bool{}
	for _, block := range file.Body.(*hclsyntax.Body).Blocks {
		if block.Type == "data" {
			// Only projects that consume external IDs need a lookup.
			continue
		}
		if block.Type != "resource" || len(block.Labels) != 2 {
			return fmt.Errorf("unexpected %s block in generated resources", block.Type)
		}
		address := strings.Join(block.Labels, ".")
		if seen[address] {
			return fmt.Errorf("duplicate resource address %s", address)
		}
		seen[address] = true
		if err := l.place(block, main); err != nil {
			return err
		}
	}
	if err := l.render(g); err != nil {
		return err
	}
	return writeLayout(g.outputDir, l.files)
}

func (l *adminLayout) render(g *Generator) error {
	for path, blocks := range l.blocks {
		l.files[path] = strings.Join(blocks, "\n\n") + "\n"
	}
	l.files[".gitignore"] = ".terraform/\n*.tfstate*\n*.tfvars\n!migration.auto.tfvars\n*.tfvars.json\n*.tfplan\n*.plan\n"
	l.files["bootstrap/provider.tf"] = generateProvider()
	l.files["bootstrap/admins.tf"] = bootstrapAdmins
	var spaces strings.Builder
	spaces.WriteString("locals {\n  space_ids = {\n    root = \"root\"\n")
	for _, space := range g.sortSpacesByDependency() {
		if space.ID != "root" {
			fmt.Fprintf(&spaces, "    %s = spacelift_space.%s.id\n", hclString(space.ID), sanitizeResourceName(space.ID))
		}
	}
	spaces.WriteString("  }\n}\n")
	l.files["bootstrap/spaces.tf"] = spaces.String()
	for _, p := range l.Projects {
		sort.Strings(p.Sources)
		child := *g
		child.manifest = &discovery.Manifest{Contexts: p.contexts}
		child.safeMode = g.safeMode && strings.HasPrefix(p.Path, "spaces/")
		l.files[p.Path+"/provider.tf"] = generateProvider()
		var wiring strings.Builder
		wiring.WriteString("variable \"space_id\" { type = string }\nvariable \"space_admin_role_id\" { type = string }\n")
		for _, key := range p.Sources {
			fmt.Fprintf(&wiring, "variable \"ids_%s\" { type = map(string) }\n", key)
		}
		if len(p.outputs) > 0 {
			wiring.WriteString("\noutput \"resource_ids\" {\n  value = jsonencode({\n")
			for _, addr := range slices.Sorted(maps.Keys(p.outputs)) {
				fmt.Fprintf(&wiring, "    %q = %s.id\n", addr, addr)
			}
			wiring.WriteString("  })\n}\n")
		}
		if len(p.external) > 0 {
			wiring.WriteString("\ndata \"spacelift_stack\" \"external_dependency\" {\n  for_each = {\n")
			for _, id := range slices.Sorted(maps.Keys(p.external)) {
				fmt.Fprintf(&wiring, "    %s = %s\n", hclString(id), hclString(id))
			}
			wiring.WriteString("  }\n  stack_id = each.value\n}\n")
		}
		l.files[p.Path+"/inputs.tf"] = wiring.String()
		l.files[p.Path+"/variables.tf"] = child.generateVariables()
		if child.manifest.SecretsCount() > 0 {
			l.files[p.Path+"/secrets.auto.tfvars.template"] = child.generateSecretsTemplate()
		}
	}
	data, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	l.files["bootstrap/layout.json"] = string(data) + "\n"
	return nil
}

// Use fresh output for a changed ownership layout. Never leave stale roots or
// combine new declarations with an earlier flat state or user-edited files.
func writeLayout(dir string, files map[string]string) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	// Stage under the output directory so generation also works on a mounted volume.
	stage, err := os.MkdirTemp(dir, ".spacebridge-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if len(entries) != 1 {
		return fmt.Errorf("multi-admin generation needs an empty output directory; choose a fresh -o path to preserve existing configuration and state")
	}
	uniquePaths := make(map[string]bool, len(files))
	for path, content := range files {
		folded := strings.ToLower(path)
		if uniquePaths[folded] {
			return fmt.Errorf("generated filename %q collides on a case-insensitive filesystem", path)
		}
		uniquePaths[folded] = true
		dst := filepath.Join(stage, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(dst, []byte(content), 0644); err != nil {
			return err
		}
	}
	entries, err = os.ReadDir(stage)
	if err != nil {
		return err
	}
	for i, entry := range entries {
		name := entry.Name()
		if err := os.Rename(filepath.Join(stage, name), filepath.Join(dir, name)); err != nil {
			// Move already published entries back into staging before its cleanup.
			for _, moved := range entries[:i] {
				err = errors.Join(err, os.Rename(filepath.Join(dir, moved.Name()), filepath.Join(stage, moved.Name())))
			}
			return err
		}
	}
	return nil
}
