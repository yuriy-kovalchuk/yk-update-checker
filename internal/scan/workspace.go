package scan

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/yuriy-kovalchuk/yk-update-checker/internal/errkind"
)

func (r *Runner) setupWorkspace() (workDir string, cleanup bool, err error) {
	if r.opts.GitCacheDir != "" {
		if err := os.MkdirAll(r.opts.GitCacheDir, 0o755); err != nil {
			return "", false, fmt.Errorf("create git cache dir: %w", err)
		}
		return r.opts.GitCacheDir, false, nil
	}
	dir, err := os.MkdirTemp("", "yk-scan-*")
	if err != nil {
		return "", false, err
	}
	return dir, true, nil
}

// scanRoot resolves the directory a scan starts in and refuses one that is missing or escapes the checkout by symlink.
func scanRoot(checkout, sub string) (repoDir, root string, err error) {
	repoDir, err = filepath.EvalSymlinks(checkout)
	if err != nil {
		return "", "", err
	}
	root, err = filepath.EvalSymlinks(filepath.Join(checkout, sub))
	if err != nil {
		return "", "", errkind.Wrap(errkind.NotFound, fmt.Errorf("path %q does not exist in the repository", sub))
	}
	if rel, err := filepath.Rel(repoDir, root); err != nil || !filepath.IsLocal(rel) {
		return "", "", errkind.Wrap(errkind.Unsupported, fmt.Errorf("path %q leads outside the repository through a symlink", sub))
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return "", "", errkind.Wrap(errkind.NotFound, fmt.Errorf("path %q is not a directory in the repository", sub))
	}
	return repoDir, root, nil
}
