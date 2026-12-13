package cli

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/progamesigner/maestro/internal/hc"
)

// maxFile is the most file.write takes in one call.
const maxFile = 8 << 20

func init() { commands["install-remote"] = (*runner).installRemote }

func (r *runner) installRemote(args []string) error {
	fs := flag.NewFlagSet("baton install-remote", flag.ContinueOnError)
	fs.SetOutput(r.Stderr)
	from := fs.String("from", "", "the mod folder whose bin/ holds the builds (default: next to this baton, or mod/ in this repository)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || pos[0] == "" {
		return errors.New("usage: baton install-remote MACHINE [--from MOD]")
	}
	machine := pos[0]
	files, ok := r.core.(hc.Files)
	if !ok {
		return errors.New("this herdr-core connection cannot write files")
	}
	uname, err := r.remote(machine, "uname -sm")
	if err != nil {
		return err
	}
	goos, goarch, err := platform(strings.TrimSpace(uname))
	if err != nil {
		return fmt.Errorf("%s: %w", machine, err)
	}
	src, err := r.build(goos, goarch, *from)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if len(data) > maxFile {
		return fmt.Errorf("%s is %d bytes, more than file.write takes (%d)", src, len(data), maxFile)
	}
	// Relative paths start at the machine's home, for file.write and machine.exec alike.
	const dst, tmp = ".local/bin/baton", ".local/bin/baton.maestro-new"
	old, err := r.existing(machine, dst)
	if err != nil {
		return err
	}
	if err := files.WriteFile(r.ctx, machine, tmp, data); err != nil {
		return fmt.Errorf("write ~/%s on %s: %w", tmp, machine, err)
	}
	if _, err := r.remote(machine, "chmod 755 "+tmp+" && mv -f "+tmp+" "+dst+" || { rm -f "+tmp+"; exit 1; }"); err != nil {
		return err
	}
	ver, err := r.remote(machine, dst+" version")
	if err != nil {
		return fmt.Errorf("installed ~/%s on %s, but it does not run: %w", dst, machine, err)
	}
	if old != "" {
		fmt.Fprintf(r.Stdout, "Replaced %s on %s.\n", strings.TrimSpace(old), machine)
	}
	fmt.Fprintf(r.Stdout, "Installed %s on %s at ~/%s (%s).\n", filepath.Base(src), machine, dst, strings.TrimSpace(ver))
	return nil
}

// existing describes the baton already at dst on machine, or "" when there is none.
// It refuses any other program there.
func (r *runner) existing(machine, dst string) (string, error) {
	res, err := r.core.Exec(r.ctx, hc.ExecSpec{Argv: []string{"sh", "-c", "test ! -e " + dst + " || " + dst + " version"}, On: machine, Timeout: 60})
	if err != nil {
		return "", fmt.Errorf("%s: check ~/%s: %w", machine, dst, err)
	}
	if res.TimedOut {
		return "", fmt.Errorf("%s: check ~/%s: timed out", machine, dst)
	}
	out := strings.TrimSpace(string(res.Stdout))
	switch {
	case res.Code == 0 && (out == "" || strings.HasPrefix(out, "baton ")):
		return out, nil
	case strings.Contains(string(res.Stderr), "baton leads a Maestro crew"):
		return "an older baton", nil // a build from before `baton version`
	}
	what := out
	if res.Code != 0 {
		what = fmt.Sprintf("exit %d: %s", res.Code, strings.TrimSpace(string(res.Stderr)))
	}
	return "", fmt.Errorf("%s: ~/%s is not baton (%s); move it away first", machine, dst, what)
}

// remote runs a shell line on machine and returns its output, or an error when it fails.
func (r *runner) remote(machine, line string) (string, error) {
	res, err := r.core.Exec(r.ctx, hc.ExecSpec{Argv: []string{"sh", "-c", line}, On: machine, Timeout: 60})
	if err != nil {
		return "", fmt.Errorf("%s: %w", machine, err)
	}
	if res.Code != 0 || res.TimedOut {
		return "", fmt.Errorf("%s: %s failed (exit %d): %s", machine, line, res.Code, strings.TrimSpace(string(res.Stderr)))
	}
	return string(res.Stdout), nil
}

// platform maps `uname -sm` to Go's names for the builds baton ships.
func platform(uname string) (string, string, error) {
	f := strings.Fields(uname)
	if len(f) != 2 {
		return "", "", fmt.Errorf("unexpected uname -sm %q", uname)
	}
	goos := map[string]string{"Linux": "linux", "Darwin": "darwin"}[f[0]]
	goarch := map[string]string{"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64"}[f[1]]
	if goos == "" || goarch == "" {
		return "", "", fmt.Errorf("no baton build for %s", uname)
	}
	return goos, goarch, nil
}

// build finds the baton build for a platform: in --from's bin/, next to this baton, or in the
// repository's mod/bin/; this baton itself when the platform is this machine's.
func (r *runner) build(goos, goarch, from string) (string, error) {
	var dirs []string
	if from != "" {
		dirs = []string{filepath.Join(from, "bin")}
	} else {
		if exe := r.exe(); exe != "" {
			dirs = append(dirs, filepath.Dir(exe))
		}
		if top, err := r.Git(r.ctx, "rev-parse", "--show-toplevel"); err == nil && strings.TrimSpace(top) != "" {
			dirs = append(dirs, filepath.Join(strings.TrimSpace(top), "mod", "bin"))
		}
	}
	name := buildName(goos, goarch)
	for _, d := range dirs {
		if p := filepath.Join(d, name); fileExists(p) {
			return p, nil
		}
	}
	if goos == runtime.GOOS && goarch == runtime.GOARCH && r.exe() != "" && fileExists(r.exe()) {
		return r.exe(), nil
	}
	return "", fmt.Errorf("no %s build in %s; run make", name, strings.Join(dirs, " or "))
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}
