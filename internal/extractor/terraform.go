package extractor

import (
	"bytes"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
)

// ProtocolTerraform marks refs that resolve against the Terraform Registry rather than a chart or image registry.
const ProtocolTerraform = "terraform"

// IsTerraform reports whether path names a Terraform configuration file.
func IsTerraform(path string) bool { return strings.EqualFold(filepath.Ext(path), ".tf") }

// Terraform extracts the provider requirements a configuration declares in required_providers blocks.
type Terraform struct{}

// NewTerraform creates a new Terraform extractor.
func NewTerraform() *Terraform { return &Terraform{} }

// Type returns "terraform".
func (*Terraform) Type() string { return "terraform" }

// Match reports whether the file is a Terraform configuration.
func (*Terraform) Match(f *File) bool { return IsTerraform(f.Path) }

// PrepareFile is a no-op; required_providers needs no cross-file state.
func (*Terraform) PrepareFile(*File) error { return nil }

// Extract reads provider pins and records missing sources or version constraints.
func (*Terraform) Extract(f *File) (string, []Ref, []SkippedRef, error) {
	var refs []Ref
	var skipped []SkippedRef
	if !bytes.Contains(f.Content, []byte("required_providers")) {
		return "", nil, nil, nil
	}
	parsed, diags := hclsyntax.ParseConfig(f.Content, f.Path, hcl.InitialPos)
	if diags.HasErrors() {
		return "", nil, nil, fmt.Errorf("invalid Terraform configuration")
	}
	for _, d := range parseRequiredProviders(parsed.Body.(*hclsyntax.Body)) {
		switch {
		case d.source == "":
			skipped = append(skipped, SkippedRef{Name: d.name(), Reason: "provider has no source"})
		case d.version == "":
			skipped = append(skipped, SkippedRef{Name: d.source, Reason: "provider has no version constraint"})
		default:
			refs = append(refs, Ref{
				Name:           d.source,
				Chart:          d.alias,
				Protocol:       ProtocolTerraform,
				Repository:     d.source,
				CurrentVersion: d.version,
			})
		}
	}
	return "", refs, skipped, nil
}

// providerDecl is one required_providers entry: the local alias, the registry source and the version constraint.
type providerDecl struct {
	alias   string
	source  string
	version string
}

// name is the label for a skip: the source when there is one, else the local alias.
func (d providerDecl) name() string {
	if d.source != "" {
		return d.source
	}
	return d.alias
}

// parseRequiredProviders keeps the source order even though HCL attributes are a map.
func parseRequiredProviders(body *hclsyntax.Body) []providerDecl {
	var decls []providerDecl
	for _, block := range body.Blocks {
		switch block.Type {
		case "terraform":
			decls = append(decls, parseRequiredProviders(block.Body)...)
		case "required_providers":
			attrs := make([]*hclsyntax.Attribute, 0, len(block.Body.Attributes))
			for _, attr := range block.Body.Attributes {
				attrs = append(attrs, attr)
			}
			sort.Slice(attrs, func(i, j int) bool { return attrs[i].SrcRange.Start.Byte < attrs[j].SrcRange.Start.Byte })
			for _, attr := range attrs {
				decls = append(decls, providerEntry(attr))
			}
		}
	}
	return decls
}

// providerEntry reads only literal source and version strings, leaving configuration aliases unevaluated.
func providerEntry(attr *hclsyntax.Attribute) providerDecl {
	d := providerDecl{alias: attr.Name}
	pairs, _ := hcl.ExprMap(attr.Expr)
	for _, pair := range pairs {
		key := literalString(pair.Key)
		switch key {
		case "source":
			d.source = literalString(pair.Value)
		case "version":
			d.version = literalString(pair.Value)
		}
	}
	return d
}

func literalString(expr hcl.Expression) string {
	value, diags := expr.Value(nil)
	if diags.HasErrors() || !value.IsKnown() || value.IsNull() || value.Type() != cty.String {
		return ""
	}
	return value.AsString()
}
