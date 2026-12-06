package extractor

import (
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

type chartDependency struct {
	Name       string `yaml:"name"`
	Version    string `yaml:"version"`
	Repository string `yaml:"repository"`
}

type chartManifest struct {
	Name         string            `yaml:"name"`
	Dependencies []chartDependency `yaml:"dependencies"`
}

// HelmChart extracts dependencies from Helm Chart.yaml files.
type HelmChart struct{}

// NewHelmChart creates a new HelmChart extractor.
func NewHelmChart() *HelmChart { return &HelmChart{} }

// Type returns "helm".
func (*HelmChart) Type() string { return "helm" }

// Match reports whether the file is a Chart.yaml.
func (*HelmChart) Match(f *File) bool {
	return strings.EqualFold(filepath.Base(f.Path), "Chart.yaml")
}

// PrepareFile is a no-op for HelmChart; cross-file preparation is not needed.
func (*HelmChart) PrepareFile(*File) error {
	return nil // HelmChart doesn't need cross-file preparation
}

// Extract parses a Chart.yaml and returns its name, its dependency chart refs and the dependencies no registry can answer.
func (*HelmChart) Extract(f *File) (string, []Ref, []SkippedRef, error) {
	var chart chartManifest
	if err := yaml.Unmarshal(f.Content, &chart); err != nil {
		return "", nil, nil, err
	}

	refs := make([]Ref, 0, len(chart.Dependencies))
	var skipped []SkippedRef
	for _, d := range chart.Dependencies {
		name := d.Name
		if name == "" {
			name = d.Repository
		}
		switch {
		case d.Repository == "":
			skipped = append(skipped, SkippedRef{Name: name, Reason: "dependency has no repository"})
		case !remoteChartRepository(d.Repository):
			skipped = append(skipped, SkippedRef{Name: name, Reason: "local or aliased repository, not a registry"})
		case d.Name == "" || d.Version == "":
			skipped = append(skipped, SkippedRef{Name: name, Reason: "dependency has no name or version"})
		default:
			protocol, repo := ParseProtocol(d.Repository)
			refs = append(refs, Ref{
				Name:           d.Name,
				Protocol:       protocol,
				Repository:     repo,
				CurrentVersion: d.Version,
			})
		}
	}
	return chart.Name, refs, skipped, nil
}

// remoteChartRepository reports whether a dependency's repository is something a registry can answer for.
func remoteChartRepository(repo string) bool {
	return !strings.HasPrefix(repo, "file://") &&
		!strings.HasPrefix(repo, "@") &&
		!strings.HasPrefix(repo, "alias:")
}
