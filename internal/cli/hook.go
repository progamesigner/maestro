package cli

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/progamesigner/maestro/internal/crew"
)

const hookMarker = "# maestro-hook"

// hookScript chains to the hook it replaced, then checks leases. It never blocks a commit when baton is missing.
func hookScript(baton string) string {
	return `#!/bin/sh
` + hookMarker + `: checks Maestro leases before a commit. Remove it with: baton hook uninstall
hooks=$(dirname "$0")
if [ -x "$hooks/pre-commit.maestro-prev" ]; then
	"$hooks/pre-commit.maestro-prev" "$@" || exit $?
fi
baton=` + shellQuote(baton) + `
[ -x "$baton" ] || baton=$(command -v baton) || { echo "maestro: baton not found; leases not checked" >&2; exit 0; }
exec "$baton" lease check --staged
`
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func (r *runner) hook(args []string) error {
	if len(args) == 0 || (args[0] != "install" && args[0] != "uninstall") {
		return errors.New("usage: baton hook install|uninstall")
	}
	fs := flag.NewFlagSet("baton hook", flag.ContinueOnError)
	fs.SetOutput(r.Stderr)
	if _, err := parse(fs, args[1:]); err != nil {
		return err
	}
	if p, _ := r.Git(r.ctx, "config", "--get", "core.hooksPath"); strings.TrimSpace(p) != "" {
		fmt.Fprintf(r.Stdout, "This repository runs hooks from %s (core.hooksPath), which baton leaves alone.\n", strings.TrimSpace(p))
		fmt.Fprintf(r.Stdout, "Add this line to its pre-commit hook instead:\n\n  %s lease check --staged || exit 1\n", shellQuote(r.Executable))
		return nil
	}
	common, err := r.Git(r.ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	dir := filepath.Join(strings.TrimSpace(common), "hooks")
	hook, prev := filepath.Join(dir, "pre-commit"), filepath.Join(dir, "pre-commit.maestro-prev")
	if args[0] == "uninstall" {
		return uninstallHook(r, hook, prev)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if old, err := os.ReadFile(hook); err == nil && !strings.Contains(string(old), hookMarker) {
		if _, err := os.Stat(prev); err == nil {
			return fmt.Errorf("%s already exists; move it away first", prev)
		}
		if err := os.Rename(hook, prev); err != nil {
			return err
		}
		fmt.Fprintf(r.Stdout, "Kept your pre-commit hook as %s; it still runs first.\n", filepath.Base(prev))
	}
	if err := os.WriteFile(hook, []byte(hookScript(r.Executable)), 0o755); err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "Installed %s. Every worktree of this repository uses it.\n", hook)
	return nil
}

func uninstallHook(r *runner, hook, prev string) error {
	old, err := os.ReadFile(hook)
	if errors.Is(err, os.ErrNotExist) || (err == nil && !strings.Contains(string(old), hookMarker)) {
		fmt.Fprintln(r.Stdout, "No Maestro hook is installed.")
		return nil
	} else if err != nil {
		return err
	}
	if err := os.Remove(hook); err != nil {
		return err
	}
	if _, err := os.Stat(prev); err == nil {
		if err := os.Rename(prev, hook); err != nil {
			return err
		}
		fmt.Fprintln(r.Stdout, "Removed the Maestro hook and restored your pre-commit hook.")
		return nil
	}
	fmt.Fprintln(r.Stdout, "Removed the Maestro hook.")
	return nil
}

// leaseCheck runs inside the pre-commit hook. It blocks only a known member committing paths that
// another member holds. Outside a crew, or when the core cannot be reached, it lets the commit through.
func (r *runner) leaseCheck(args []string) int {
	fs, id := r.flags("lease check")
	staged := fs.Bool("staged", false, "check the paths staged for commit")
	if _, err := parse(fs, args); err != nil {
		return 2
	}
	if !*staged {
		fmt.Fprintln(r.Stderr, "baton: usage: baton lease check --staged")
		return 2
	}
	if *id == "" && r.Getenv("MAESTRO_MEMBER") == "" && r.Getenv("HC_TERMINAL_ID") == "" {
		return 0
	}
	core, closeCore, err := r.Dial(r.ctx, r.Getenv("MAESTRO_HUB"))
	if err != nil {
		fmt.Fprintln(r.Stderr, "maestro: cannot reach herdr-core; leases not checked:", err)
		return 0
	}
	defer closeCore()
	r.core = core
	r.st = &crew.Store{Core: core, Now: r.Now}
	c, err := r.crew(*id)
	if err != nil {
		if *id != "" {
			fmt.Fprintln(r.Stderr, "maestro: leases not checked:", err)
		}
		return 0
	}
	me := r.me(c)
	if me == crew.You && *id == "" {
		return 0 // a terminal that is not in the crew
	}
	out, err := r.Git(r.ctx, "diff", "--cached", "--name-only", "-z")
	if err != nil {
		fmt.Fprintln(r.Stderr, "maestro: leases not checked:", err)
		return 0
	}
	var paths []string
	for _, p := range strings.Split(out, "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	conflicts := c.Check(me, paths, r.now())
	if len(conflicts) == 0 {
		return 0
	}
	fmt.Fprintf(r.Stderr, "maestro: %s cannot commit files that other members hold:\n", me)
	holders := map[string]bool{}
	for _, cf := range conflicts {
		fmt.Fprintf(r.Stderr, "  %s  (%s holds %s until %s)\n", cf.Path, cf.Lease.Member, cf.Lease.Glob, cf.Lease.Expires.Local().Format("15:04"))
		holders[cf.Lease.Member] = true
	}
	var at []string
	for h := range holders {
		at = append(at, "@"+h)
	}
	fmt.Fprintf(r.Stderr, "Unstage them with git restore --staged <path>, or ask: baton cue \"%s may I take these files?\"\n", strings.Join(at, " "))
	return 1
}
