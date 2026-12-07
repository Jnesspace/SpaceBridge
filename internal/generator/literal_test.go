package generator

import (
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"

	"github.com/jnesspace/spacebridge/internal/discovery"
	"github.com/jnesspace/spacebridge/internal/models"
)

func TestGeneratedLiterals(t *testing.T) {
	name := "Example \"context\"\nsecond line"
	value := "${VALUE} \"%{ if x }\"\t\a"
	hook := `echo "${SPACELIFT_STACK_ID}" '%{test}' '$${already_escaped}'`
	policy := "package example\nmsg := `\nEOT\n${VALUE}\n%{ if x }\n`"
	g := New(&discovery.Manifest{
		Contexts: []models.Context{{
			ID: "context", Name: name, Space: "root", Description: &value,
			Hooks: models.Hooks{BeforeInit: []string{hook}},
			Config: []models.ConfigElement{
				{ID: "var", Type: "ENVIRONMENT_VARIABLE", Value: value},
				{ID: "secret", Type: "ENVIRONMENT_VARIABLE", WriteOnly: true},
			},
		}},
		Policies: []models.Policy{{ID: "policy", Space: "root", Body: policy}},
	}, t.TempDir())

	mainTF, err := g.generateMain()
	if err != nil {
		t.Fatal(err)
	}
	config := mainTF + "\n" + g.generateVariables()
	file, diags := hclsyntax.ParseConfig([]byte(config), "generated.tf", hcl.InitialPos)
	if diags.HasErrors() {
		t.Fatal(diags.Error())
	}

	for _, check := range []struct {
		kind      string
		label     string
		attribute string
		want      cty.Value
	}{
		{"resource", "context", "name", cty.StringVal(name)},
		{"resource", "context", "description", cty.StringVal(value)},
		{"resource", "context", "before_init", cty.TupleVal([]cty.Value{cty.StringVal(hook)})},
		{"resource", "context_var", "value", cty.StringVal(value)},
		{"resource", "policy", "body", cty.StringVal(policy)},
		{"variable", "secret_context_secret", "description", cty.StringVal("Secret for context '" + name + "', config 'secret' (ENVIRONMENT_VARIABLE)")},
	} {
		var attr *hclsyntax.Attribute
		for _, block := range file.Body.(*hclsyntax.Body).Blocks {
			if block.Type == check.kind && block.Labels[len(block.Labels)-1] == check.label {
				attr = block.Body.Attributes[check.attribute]
				break
			}
		}
		if attr == nil {
			t.Fatalf("missing %s.%s", check.label, check.attribute)
		}
		got, diags := attr.Expr.Value(nil)
		if diags.HasErrors() || !got.RawEquals(check.want) {
			t.Errorf("%s.%s = %s, want %s (%s)", check.label, check.attribute, got.GoString(), check.want.GoString(), diags.Error())
		}
	}

	if _, diags := hclsyntax.ParseConfig([]byte(g.generateSecretsTemplate()), "secrets.auto.tfvars", hcl.InitialPos); diags.HasErrors() {
		t.Fatalf("invalid secret template: %s", diags.Error())
	}
}

func TestPolicyBodyLiteral(t *testing.T) {
	for _, body := range []string{
		"  package example\n  # ${SHELL} %{ value }\n",
		"EOT\n# EOF without newline",
		"# text\nEOT\n",
		"# Windows line ending\r\n",
		"",
	} {
		config := "body = " + policyBodyLiteral(body) + "\n"
		f, diags := hclsyntax.ParseConfig([]byte(config), "policy.tf", hcl.InitialPos)
		if diags.HasErrors() {
			t.Fatalf("could not parse policy body %q: %s", body, diags.Error())
		}
		value, diags := f.Body.(*hclsyntax.Body).Attributes["body"].Expr.Value(nil)
		if diags.HasErrors() || value.AsString() != body {
			t.Errorf("policy body %q decoded as %s (%s)", body, value.GoString(), diags.Error())
		}
	}
}
