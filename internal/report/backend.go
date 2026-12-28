package report

import "context"

// Backend stores reports: the Kubernetes API in a cluster, a directory locally.
type Backend interface {
	ListRepositoryScans(ctx context.Context) ([]RepositoryScan, error)
	PutRepositoryScan(ctx context.Context, rs *RepositoryScan) error
	DeleteRepositoryScan(ctx context.Context, name, version string) error
	// ListDependencies returns every Dependency, or one repository's when repo is set.
	ListDependencies(ctx context.Context, repo string) ([]Dependency, error)
	PutDependency(ctx context.Context, d *Dependency) error
	DeleteDependency(ctx context.Context, name, version string) error
}
