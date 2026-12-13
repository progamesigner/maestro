package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ensureHooks installs the git lease hooks in the repository that holds dir, and with claude the Claude Code
// hook too, unless they are there already. It tells w what it did. Failures are warnings: the crew still runs.
func (r *runner) ensureHooks(dir string, claude bool, w io.Writer) {
	in := *r
	in.Stdout = w
	git := r.Git
	in.Git = func(ctx context.Context, args ...string) (string, error) {
		return git(ctx, append([]string{"-C", dir}, args...)...)
	}
	common, err := in.Git(r.ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		fmt.Fprintf(w, "%s is not in a git repository, so no lease hooks were installed; leases stay advisory.\n", dir)
		return
	}
	hooks := filepath.Join(strings.TrimSpace(common), "hooks")
	hooksPath, _ := in.Git(r.ctx, "config", "--get", "core.hooksPath")
	if strings.TrimSpace(hooksPath) != "" || !hasFile(filepath.Join(hooks, "pre-commit"), hookMarker) || !hasFile(filepath.Join(hooks, "pre-push"), hookMarker) {
		fmt.Fprintln(w, "Installing the lease hooks in this repository (skip with --no-hooks):")
		if err := in.hook([]string{"install"}); err != nil {
			fmt.Fprintln(r.Stderr, "baton: could not install the lease hooks:", err)
		}
	}
	if !claude {
		return
	}
	top, err := in.Git(r.ctx, "rev-parse", "--show-toplevel")
	if err != nil || hasFile(filepath.Join(strings.TrimSpace(top), filepath.FromSlash(localSettings)), toolCheck) {
		return
	}
	if err := in.hook([]string{"install", "--claude"}); err != nil {
		fmt.Fprintln(r.Stderr, "baton: could not install the Claude Code lease hook:", err)
	}
}

func hasFile(name, text string) bool {
	b, err := os.ReadFile(name)
	return err == nil && strings.Contains(string(b), text)
}
