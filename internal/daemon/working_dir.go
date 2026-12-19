package daemon

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// resolveWorkingDir enforces the per-request working_dir policy: when omitted,
// the configured default is used. An explicit request must be an existing
// absolute directory inside the configured default working_dir (after symlink
// resolution), so clients cannot point commands at arbitrary host paths.
func resolveWorkingDir(defaultDir, requested string) (string, error) {
	if requested == "" {
		return defaultDir, nil
	}
	if defaultDir == "" {
		return "", fmt.Errorf("per-request working_dir is not allowed when execution.working_dir is unset")
	}
	if !filepath.IsAbs(requested) {
		return "", fmt.Errorf("working_dir must be an absolute path: %s", requested)
	}

	rootAbs, err := filepath.Abs(defaultDir)
	if err != nil {
		return "", fmt.Errorf("invalid configured working_dir %s: %w", defaultDir, err)
	}
	rootReal, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		return "", fmt.Errorf("configured working_dir %s is not accessible: %w", defaultDir, err)
	}
	rootInfo, err := os.Stat(rootReal)
	if err != nil {
		return "", fmt.Errorf("configured working_dir %s is not accessible: %w", defaultDir, err)
	}
	if !rootInfo.IsDir() {
		return "", fmt.Errorf("configured working_dir %s is not a directory", defaultDir)
	}

	reqAbs := filepath.Clean(requested)
	reqReal, err := filepath.EvalSymlinks(reqAbs)
	if err != nil {
		return "", fmt.Errorf("working_dir %s is not accessible: %w", requested, err)
	}
	reqInfo, err := os.Stat(reqReal)
	if err != nil {
		return "", fmt.Errorf("working_dir %s is not accessible: %w", requested, err)
	}
	if !reqInfo.IsDir() {
		return "", fmt.Errorf("working_dir %s is not a directory", requested)
	}

	rel, err := filepath.Rel(rootReal, reqReal)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("working_dir %s is outside configured execution.working_dir %s", requested, defaultDir)
	}
	return reqReal, nil
}
