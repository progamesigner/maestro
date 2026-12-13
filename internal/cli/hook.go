package cli

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/progamesigner/maestro/internal/crew"
)

const hookMarker = "# maestro-hook"

// gitHooks are the git hooks baton installs, each with the check it runs.
var gitHooks = []struct{ name, check string }{
	{"pre-commit", "--staged"},
	{"pre-push", "--push"},
}

// stdin is where lease check reads the refs git pushes and the Claude Code hook input.
var stdin io.Reader = os.Stdin

// hookScript chains to the hook it replaced, then checks leases. It never blocks when baton is missing.
// Both hooks get git's standard input, which pre-push needs, so the script keeps a copy.
func hookScript(name, check, baton string) string {
	return `#!/bin/sh
` + hookMarker + `: checks Maestro leases before a ` + strings.TrimPrefix(name, "pre-") + `. Remove it with: baton hook uninstall
hooks=$(dirname "$0")
input=$(cat)
if [ -x "$hooks/` + name + `.maestro-prev" ]; then
	printf '%s\n' "$input" | "$hooks/` + name + `.maestro-prev" "$@" || exit $?
fi
baton=` + shellQuote(baton) + `
[ -x "$baton" ] || baton=$(command -v baton) || { echo "maestro: baton not found; leases not checked" >&2; exit 0; }
printf '%s\n' "$input" | "$baton" lease check ` + check + `
`
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func (r *runner) hook(args []string) error {
	if len(args) == 0 || (args[0] != "install" && args[0] != "uninstall") {
		return errors.New("usage: baton hook install|uninstall [--claude]")
	}
	fs := flag.NewFlagSet("baton hook", flag.ContinueOnError)
	fs.SetOutput(r.Stderr)
	claude := fs.Bool("claude", false, "the Claude Code PreToolUse hook in .claude/settings.local.json instead of the git hooks")
	if _, err := parse(fs, args[1:]); err != nil {
		return err
	}
	if *claude {
		return r.claudeHook(args[0] == "install")
	}
	if p, _ := r.Git(r.ctx, "config", "--get", "core.hooksPath"); strings.TrimSpace(p) != "" {
		fmt.Fprintf(r.Stdout, "This repository runs hooks from %s (core.hooksPath), which baton leaves alone.\n", strings.TrimSpace(p))
		fmt.Fprintln(r.Stdout, "Add these lines to its hooks instead:")
		for _, h := range gitHooks {
			fmt.Fprintf(r.Stdout, "\n  %s:  %s lease check %s || exit 1\n", h.name, shellQuote(r.Executable), h.check)
		}
		fmt.Fprintln(r.Stdout, "\nThe pre-push line needs the hook's standard input, so put it where the hook has not read it yet.")
		return nil
	}
	common, err := r.Git(r.ctx, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	dir := filepath.Join(strings.TrimSpace(common), "hooks")
	if args[0] == "uninstall" {
		for _, h := range gitHooks {
			if err := uninstallHook(r, dir, h.name); err != nil {
				return err
			}
		}
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, h := range gitHooks {
		if err := installHook(r, dir, h.name, h.check); err != nil {
			return err
		}
	}
	fmt.Fprintln(r.Stdout, "Every worktree of this repository uses them.")
	return nil
}

func installHook(r *runner, dir, name, check string) error {
	hook, prev := filepath.Join(dir, name), filepath.Join(dir, name+".maestro-prev")
	if old, err := os.ReadFile(hook); err == nil && !strings.Contains(string(old), hookMarker) {
		if _, err := os.Stat(prev); err == nil {
			return fmt.Errorf("%s already exists; move it away first", prev)
		}
		if err := os.Rename(hook, prev); err != nil {
			return err
		}
		fmt.Fprintf(r.Stdout, "Kept your %s hook as %s; it still runs first.\n", name, filepath.Base(prev))
	}
	if err := os.WriteFile(hook, []byte(hookScript(name, check, r.Executable)), 0o755); err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "Installed %s.\n", hook)
	return nil
}

func uninstallHook(r *runner, dir, name string) error {
	hook, prev := filepath.Join(dir, name), filepath.Join(dir, name+".maestro-prev")
	old, err := os.ReadFile(hook)
	if errors.Is(err, os.ErrNotExist) || (err == nil && !strings.Contains(string(old), hookMarker)) {
		fmt.Fprintf(r.Stdout, "No Maestro %s hook is installed.\n", name)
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
		fmt.Fprintf(r.Stdout, "Removed the Maestro %s hook and restored yours.\n", name)
		return nil
	}
	fmt.Fprintf(r.Stdout, "Removed the Maestro %s hook.\n", name)
	return nil
}

// leaseCheck runs inside the git and Claude Code hooks. It blocks only a known member touching paths that
// another member holds. Outside a crew, or when the core cannot be reached, it lets the change through.
func (r *runner) leaseCheck(args []string) int {
	fs, id := r.flags("lease check")
	staged := fs.Bool("staged", false, "check the paths staged for commit (pre-commit)")
	push := fs.Bool("push", false, "check the files changed by the pushed commits, read from git on stdin (pre-push)")
	tool := fs.Bool("tool", false, "check the file in a Claude Code PreToolUse hook input on stdin")
	if _, err := parse(fs, args); err != nil {
		return 2
	}
	if n := btoi(*staged) + btoi(*push) + btoi(*tool); n != 1 {
		fmt.Fprintln(r.Stderr, "baton: usage: baton lease check --staged|--push|--tool")
		return 2
	}
	blocked := 1
	if *tool {
		blocked = 2 // Claude Code blocks a tool call only on exit 2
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
	var paths []string
	switch {
	case *staged:
		paths, err = r.gitPaths("diff", "--cached", "--name-only", "-z")
	case *push:
		paths, err = r.pushedPaths(stdin)
	case *tool:
		paths, err = r.toolPaths(stdin)
	}
	if err != nil {
		fmt.Fprintln(r.Stderr, "maestro: leases not checked:", err)
		return 0
	}
	conflicts := c.Check(me, paths, r.now())
	if len(conflicts) == 0 {
		return 0
	}
	verb := map[bool]string{true: "push commits that change", false: "commit"}[*push]
	if *tool {
		verb = "edit"
	}
	fmt.Fprintf(r.Stderr, "maestro: %s cannot %s files that other members hold:\n", me, verb)
	holders := map[string]bool{}
	var at []string
	for _, cf := range conflicts {
		fmt.Fprintf(r.Stderr, "  %s  (%s holds %s until %s)\n", cf.Path, cf.Lease.Member, cf.Lease.Glob, cf.Lease.Expires.Local().Format("15:04"))
		if !holders[cf.Lease.Member] {
			holders[cf.Lease.Member] = true
			at = append(at, "@"+cf.Lease.Member)
		}
	}
	ask := fmt.Sprintf("baton cue \"%s may I take these files?\"", strings.Join(at, " "))
	switch {
	case *staged:
		fmt.Fprintf(r.Stderr, "Unstage them with git restore --staged <path>, or ask: %s\n", ask)
	case *push:
		fmt.Fprintf(r.Stderr, "Wait until the lease ends or is dropped, or ask: %s\n", ask)
	default:
		fmt.Fprintf(r.Stderr, "Leave the file alone and work on something else, or ask: %s\n", ask)
	}
	return blocked
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// gitPaths runs a git command that prints NUL-separated paths.
func (r *runner) gitPaths(args ...string) ([]string, error) {
	out, err := r.Git(r.ctx, args...)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, p := range strings.Split(out, "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths, nil
}

// pushedPaths lists the files changed by the commits that the pre-push input says are going to the remote.
// Each input line is "<local ref> <local sha> <remote ref> <remote sha>".
func (r *runner) pushedPaths(in io.Reader) ([]string, error) {
	seen := map[string]bool{}
	var paths []string
	sc := bufio.NewScanner(in)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) != 4 {
			continue
		}
		local, remote := f[1], f[3]
		if strings.Trim(local, "0") == "" {
			continue // a deletion pushes no commits
		}
		// The commits the remote lacks; for a new branch, or a remote tip we never fetched, those no remote branch has.
		span := []string{local, "--not", "--remotes"}
		if strings.Trim(remote, "0") != "" {
			if _, err := r.Git(r.ctx, "cat-file", "-e", remote+"^{commit}"); err == nil {
				span = []string{local, "^" + remote}
			}
		}
		names, err := r.gitPaths(append([]string{"log", "--format=", "--name-only", "--no-renames", "-z"}, span...)...)
		if err != nil {
			return nil, err
		}
		for _, p := range names {
			if !seen[p] {
				seen[p] = true
				paths = append(paths, p)
			}
		}
	}
	return paths, sc.Err()
}
