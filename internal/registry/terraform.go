package registry

import (
	"context"
	"fmt"
	"strings"

	"github.com/Masterminds/semver/v3"
	hversion "github.com/hashicorp/go-version"

	"github.com/yuriy-kovalchuk/yk-update-checker/internal/errkind"
)

// terraformRegistry is the default Terraform registry. Only namespace/type sources resolve against it; a
// custom-registry source (a host prefix) is refused so the caller can say why rather than guess a host.
const terraformRegistry = "registry.terraform.io"

// terraformProviderVersion is one entry of the /versions response; only the version string is read.
type terraformProviderVersion struct {
	Version string `json:"version"`
}

// terraformVersions is the /versions response body.
type terraformVersions struct {
	Versions []terraformProviderVersion `json:"versions"`
}

// ParseTerraformSource splits a required_providers source into the namespace and type the default registry
// serves. It reports false for a custom-registry or malformed source, so the caller reports it unsupported
// instead of resolving against the wrong host.
func ParseTerraformSource(source string) (namespace, providerType string, ok bool) {
	trimmed := strings.TrimPrefix(source, terraformRegistry+"/")
	parts := strings.Split(trimmed, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" || strings.Contains(parts[0], ".") {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// LatestTerraformProvider returns the newest stable version the default Terraform registry serves for source.
// It returns an empty string, nil error when the provider has no stable release yet.
func LatestTerraformProvider(ctx context.Context, cache *IndexCache, source string) (string, error) {
	namespace, providerType, ok := ParseTerraformSource(source)
	if !ok {
		return "", errkind.Wrap(errkind.Unsupported, fmt.Errorf("terraform source %q is not a %s namespace/type", source, terraformRegistry))
	}
	latest, err := getOrDo(ctx, cache, "terraform-provider", cache.tfLatest, namespace+"/"+providerType, func(ctx context.Context) (string, error) {
		return cache.fetchTerraformLatest(ctx, namespace, providerType)
	})
	return latest, classify(err)
}

func (c *IndexCache) fetchTerraformLatest(ctx context.Context, namespace, providerType string) (string, error) {
	u := fmt.Sprintf("%s/v1/providers/%s/%s/versions", c.terraformBase, namespace, providerType)
	var body terraformVersions
	if _, err := c.getJSON(ctx, c.httpClient, u, "application/json", &body); err != nil {
		return "", err
	}
	return latestStableProviderVersion(body), nil
}

// latestStableProviderVersion picks the highest non-prerelease version, the same shape a chart index resolves to.
func latestStableProviderVersion(body terraformVersions) string {
	var best *semver.Version
	for _, entry := range body.Versions {
		v, err := semver.NewVersion(entry.Version)
		if err != nil || v.Prerelease() != "" {
			continue
		}
		if best == nil || v.GreaterThan(best) {
			best = v
		}
	}
	if best == nil {
		return ""
	}
	return best.Original()
}

// TerraformConstraintSatisfied reports whether version satisfies a Terraform version constraint. The constraint
// grammar is hashicorp's — the one the Terraform CLI itself uses — because Masterminds/semver's "~>" is stricter
// and would misjudge a bump the repo's constraint still allows.
func TerraformConstraintSatisfied(constraint, version string) (bool, error) {
	constraints, err := hversion.NewConstraint(constraint)
	if err != nil {
		return false, errkind.Wrap(errkind.InvalidVersion, fmt.Errorf("invalid terraform constraint %q: %w", constraint, err))
	}
	v, err := hversion.NewVersion(version)
	if err != nil {
		return false, errkind.Wrap(errkind.InvalidVersion, fmt.Errorf("invalid terraform version %q: %w", version, err))
	}
	return constraints.Check(v), nil
}
