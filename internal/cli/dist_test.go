package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/progamesigner/maestro/internal/hc"
	"github.com/progamesigner/maestro/internal/hctest"
)

// distEnv runs baton with HOME, the executable and the repository in temp dirs.
type distEnv struct {
	t    *testing.T
	core *hctest.FileCore
	env  map[string]string
	exe  string
	top  string // what git rev-parse --show-toplevel answers; "" means not in a repository
}

func newDist(t *testing.T) *distEnv {
	d := &distEnv{t: t, core: hctest.NewFileCore(), env: map[string]string{"HOME": filepath.Join(t.TempDir(), "home")}}
	d.exe = filepath.Join(t.TempDir(), "baton")
	write(t, d.exe, "running baton", 0o755)
	return d
}

func write(t *testing.T, p, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// modFolder makes a mod folder with a build for this machine and one for linux/arm64.
func modFolder(t *testing.T, name string) string {
	src := filepath.Join(t.TempDir(), "mod")
	write(t, filepath.Join(src, "mod.json"), `{"name":"`+name+`","main":"main.js"}`, 0o644)
	write(t, filepath.Join(src, "main.js"), "// panel", 0o644)
	write(t, filepath.Join(src, "bin", buildName(runtime.GOOS, runtime.GOARCH)), "host build", 0o755)
	write(t, filepath.Join(src, "bin", "baton-linux-arm64"), "arm build", 0o755)
	return src
}

func (d *distEnv) run(args ...string) (string, string, int) {
	d.t.Helper()
	var out, errb bytes.Buffer
	e := Env{
		Getenv: func(k string) string { return d.env[k] },
		Stdout: &out, Stderr: &errb, Executable: d.exe,
		Dial: func(context.Context) (hc.Full, func(), error) { return d.core, func() {}, nil },
		Git: func(_ context.Context, args ...string) (string, error) {
			if d.top == "" {
				return "", errors.New("not a git repository")
			}
			return d.top + "\n", nil
		},
	}
	code := Run(context.Background(), e, args)
	return out.String(), errb.String(), code
}

func (d *distEnv) ok(args ...string) string {
	d.t.Helper()
	out, errs, code := d.run(args...)
	if code != 0 {
		d.t.Fatalf("baton %s: exit %d: %s", strings.Join(args, " "), code, errs)
	}
	return out
}

func (d *distEnv) fails(want string, args ...string) {
	d.t.Helper()
	_, errs, code := d.run(args...)
	if code == 0 || !strings.Contains(errs, want) {
		d.t.Fatalf("baton %s: exit %d, stderr %q; want an error with %q", strings.Join(args, " "), code, errs, want)
	}
}

func (d *distEnv) installed() string {
	return filepath.Join(d.env["HOME"], ".config", "herdr-app", "mods", "maestro")
}

func TestVersionNeedsNoCore(t *testing.T) {
	old := Version
	Version = "v1.2.3"
	defer func() { Version = old }()
	var out bytes.Buffer
	e := Env{Getenv: func(string) string { return "" }, Stdout: &out, Stderr: &out,
		Dial: func(context.Context) (hc.Full, func(), error) { return nil, nil, errors.New("no core") }}
	if code := Run(context.Background(), e, []string{"version"}); code != 0 {
		t.Fatalf("exit %d: %s", code, out.String())
	}
	if want := "baton v1.2.3 " + runtime.GOOS + "/" + runtime.GOARCH + "\n"; out.String() != want {
		t.Fatalf("version printed %q, want %q", out.String(), want)
	}
}

func TestModInstallCopies(t *testing.T) {
	d := newDist(t)
	src := modFolder(t, "maestro")
	other := filepath.Join(filepath.Dir(d.installed()), "other")
	write(t, filepath.Join(other, "mod.json"), `{"name":"other"}`, 0o644)

	d.ok("mod", "install", "--from", src)
	dst := d.installed()
	if got := read(t, filepath.Join(dst, "main.js")); got != "// panel" {
		t.Fatalf("main.js = %q", got)
	}
	if got := read(t, filepath.Join(dst, "bin", "baton")); got != "host build" {
		t.Fatalf("bin/baton = %q, want the host build", got)
	}
	if fi, _ := os.Stat(filepath.Join(dst, "bin", "baton")); fi.Mode().Perm()&0o111 == 0 {
		t.Fatalf("bin/baton is not executable: %v", fi.Mode())
	}
	if fi, _ := os.Lstat(dst); !fi.IsDir() {
		t.Fatalf("%s is not a folder", dst)
	}

	// A reinstall replaces the folder whole: files gone from the source go away.
	write(t, filepath.Join(dst, "stale.js"), "old", 0o644)
	d.ok("mod", "install", "--from", src)
	if _, err := os.Stat(filepath.Join(dst, "stale.js")); err == nil {
		t.Fatal("reinstall kept stale.js")
	}
	if got := read(t, filepath.Join(other, "mod.json")); got != `{"name":"other"}` {
		t.Fatalf("another mod was touched: %q", got)
	}
	leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(dst), ".maestro-*"))
	if len(leftovers) > 0 {
		t.Fatalf("temporary folders left behind: %v", leftovers)
	}
}

func TestModInstallUsesXDGAndDir(t *testing.T) {
	d := newDist(t)
	src := modFolder(t, "maestro")
	d.env["XDG_CONFIG_HOME"] = filepath.Join(t.TempDir(), "cfg")
	d.ok("mod", "install", "--from", src)
	if _, err := os.Stat(filepath.Join(d.env["XDG_CONFIG_HOME"], "herdr-app", "mods", "maestro", "mod.json")); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "elsewhere", "maestro")
	d.ok("mod", "install", "--from", src, "--dir", dir)
	if _, err := os.Stat(filepath.Join(dir, "bin", "baton")); err != nil {
		t.Fatal(err)
	}
}

func TestModInstallFallsBackToThisBaton(t *testing.T) {
	d := newDist(t)
	src := modFolder(t, "maestro")
	os.Remove(filepath.Join(src, "bin", buildName(runtime.GOOS, runtime.GOARCH)))
	d.ok("mod", "install", "--from", src)
	if got := read(t, filepath.Join(d.installed(), "bin", "baton")); got != "running baton" {
		t.Fatalf("bin/baton = %q, want this baton", got)
	}
}

func TestModInstallFindsSource(t *testing.T) {
	d := newDist(t)
	// A build run from the repository's mod/bin installs the mod around it.
	src := modFolder(t, "maestro")
	d.exe = filepath.Join(src, "bin", buildName(runtime.GOOS, runtime.GOARCH))
	d.ok("mod", "install")
	if _, err := os.Stat(filepath.Join(d.installed(), "main.js")); err != nil {
		t.Fatal(err)
	}

	// Otherwise mod/ at the top of the repository.
	d = newDist(t)
	d.top = filepath.Dir(modFolder(t, "maestro"))
	d.ok("mod", "install")
	if _, err := os.Stat(filepath.Join(d.installed(), "main.js")); err != nil {
		t.Fatal(err)
	}

	// Run from an installed copy, it skips that copy and installs the repository's mod/.
	installedExe := filepath.Join(d.installed(), "bin", "baton")
	d.exe = installedExe
	d.top = filepath.Dir(modFolder(t, "maestro"))
	write(t, filepath.Join(d.top, "mod", "main.js"), "// newer panel", 0o644)
	d.ok("mod", "install")
	if got := read(t, filepath.Join(d.installed(), "main.js")); got != "// newer panel" {
		t.Fatalf("main.js = %q, want the repository's", got)
	}

	d = newDist(t)
	d.fails("cannot find the Maestro mod folder", "mod", "install")
}

func TestModInstallRefusesOtherFolders(t *testing.T) {
	d := newDist(t)
	d.fails("is not a Maestro mod", "mod", "install", "--from", modFolder(t, "other"))

	src := modFolder(t, "maestro")
	dst := d.installed()
	write(t, filepath.Join(dst, "mod.json"), `{"name":"someone-else"}`, 0o644)
	d.fails("is not a Maestro mod", "mod", "install", "--from", src)
	d.fails("is not a Maestro mod", "mod", "install", "--from", src, "--link")
	if got := read(t, filepath.Join(dst, "mod.json")); got != `{"name":"someone-else"}` {
		t.Fatalf("the other folder was changed: %q", got)
	}

	plain := filepath.Join(t.TempDir(), "notes")
	write(t, filepath.Join(plain, "todo.txt"), "keep", 0o644)
	d.fails("is not a Maestro mod", "mod", "install", "--from", src, "--dir", plain)
	d.fails("is not a Maestro mod", "mod", "uninstall", "--dir", plain)
	if got := read(t, filepath.Join(plain, "todo.txt")); got != "keep" {
		t.Fatalf("todo.txt = %q", got)
	}
}

func TestModInstallLink(t *testing.T) {
	d := newDist(t)
	src := modFolder(t, "maestro")
	d.ok("mod", "install", "--from", src) // a copy first; --link replaces it
	d.ok("mod", "install", "--from", src, "--link")
	dst := d.installed()
	if target, err := os.Readlink(dst); err != nil || target != src {
		t.Fatalf("%s links to %q (%v), want %s", dst, target, err, src)
	}
	bin := filepath.Join(src, "bin", "baton")
	if target, err := os.Readlink(bin); err != nil || target != buildName(runtime.GOOS, runtime.GOARCH) {
		t.Fatalf("bin/baton links to %q (%v)", target, err)
	}
	// Linking again is fine, and a copy made later leaves the link's bin/baton out of the copy.
	d.ok("mod", "install", "--from", src, "--link")
	d.ok("mod", "install", "--from", src)
	if fi, _ := os.Lstat(filepath.Join(dst, "bin", "baton")); fi.Mode()&os.ModeSymlink != 0 {
		t.Fatal("the copy's bin/baton is a link")
	}

	// Without a build, --link puts a copy of this baton in the source's bin/.
	d = newDist(t)
	src = modFolder(t, "maestro")
	os.Remove(filepath.Join(src, "bin", buildName(runtime.GOOS, runtime.GOARCH)))
	d.ok("mod", "install", "--from", src, "--link")
	if got := read(t, filepath.Join(d.installed(), "bin", "baton")); got != "running baton" {
		t.Fatalf("bin/baton = %q", got)
	}

	// Linking again through the installed link only refreshes bin/baton, instead of linking it to itself.
	out := d.ok("mod", "install", "--from", d.installed(), "--link")
	if !strings.Contains(out, "already links") {
		t.Fatalf("relink said %q", out)
	}
	if target, err := os.Readlink(d.installed()); err != nil || target != src {
		t.Fatalf("%s links to %q (%v), want %s", d.installed(), target, err, src)
	}
}

func TestModInstallSymlinkedSource(t *testing.T) {
	d := newDist(t)
	src := modFolder(t, "maestro")
	alias := filepath.Join(t.TempDir(), "modlink")
	if err := os.Symlink(src, alias); err != nil {
		t.Fatal(err)
	}
	d.ok("mod", "install", "--from", alias)
	for _, f := range []string{"mod.json", "main.js", "bin/baton", installedMarker} {
		if _, err := os.Stat(filepath.Join(d.installed(), f)); err != nil {
			t.Errorf("the install from a linked source lacks %s: %v", f, err)
		}
	}
	d.ok("mod", "install", "--from", alias, "--link")
	if target, _ := os.Readlink(d.installed()); target != src {
		t.Fatalf("linked to %q, want the resolved %s", target, src)
	}
}

func TestModInstallRefusesNesting(t *testing.T) {
	d := newDist(t)
	src := modFolder(t, "maestro")
	d.fails("one is inside the other", "mod", "install", "--from", src, "--dir", filepath.Join(src, "sub", "maestro"))
	d.fails("one is inside the other", "mod", "install", "--from", src, "--dir", filepath.Join(src, "sub", "maestro"), "--link")
	d.fails("baton leaves it alone", "mod", "install", "--from", src, "--dir", filepath.Dir(src))
	if _, err := os.Stat(filepath.Join(src, "sub")); err == nil {
		t.Fatal("a refused install created folders in the source")
	}
	// A copy cannot be installed over itself either.
	d.ok("mod", "install", "--from", src)
	d.fails("one is inside the other", "mod", "install", "--from", d.installed())
	if _, err := os.Stat(filepath.Join(d.installed(), "mod.json")); err != nil {
		t.Fatal(err)
	}
}

func TestModSourceCheckoutIsNeverReplaced(t *testing.T) {
	d := newDist(t)
	src := modFolder(t, "maestro")
	d.fails("not a Maestro mod that baton installed", "mod", "uninstall", "--dir", src)
	d.fails("not a Maestro mod that baton installed", "mod", "install", "--from", modFolder(t, "maestro"), "--dir", src)
	d.fails("not a Maestro mod that baton installed", "mod", "install", "--from", modFolder(t, "maestro"), "--dir", src, "--link")
	if got := read(t, filepath.Join(src, "main.js")); got != "// panel" {
		t.Fatalf("the source's main.js = %q", got)
	}
}

func TestModDanglingLink(t *testing.T) {
	d := newDist(t)
	src := modFolder(t, "maestro")
	d.ok("mod", "install", "--from", src, "--link")
	os.RemoveAll(src) // the worktree behind make link was removed
	d.ok("mod", "uninstall")
	if _, err := os.Lstat(d.installed()); err == nil {
		t.Fatal("the dangling link is still there")
	}

	src = modFolder(t, "maestro")
	d.ok("mod", "install", "--from", src, "--link")
	os.RemoveAll(src)
	d.ok("mod", "install", "--from", modFolder(t, "maestro"))
	if fi, err := os.Lstat(d.installed()); err != nil || !fi.IsDir() {
		t.Fatalf("install over a dangling link: %v, %v", fi, err)
	}
}

func TestRelativeExecutableIsIgnored(t *testing.T) {
	d := newDist(t)
	src := modFolder(t, "maestro")
	t.Chdir(src)
	d.exe = filepath.Join("bin", "baton")
	write(t, filepath.Join(src, "bin", "baton"), "cwd baton", 0o755)
	d.fails("cannot find the Maestro mod folder", "mod", "install")
	os.Remove(filepath.Join(src, "bin", buildName(runtime.GOOS, runtime.GOARCH)))
	d.fails("no "+buildName(runtime.GOOS, runtime.GOARCH)+" build", "mod", "install", "--from", src)
}

func TestModUninstall(t *testing.T) {
	d := newDist(t)
	src := modFolder(t, "maestro")
	if out := d.ok("mod", "uninstall"); !strings.Contains(out, "No Maestro mod") {
		t.Fatalf("uninstall with nothing installed said %q", out)
	}
	d.ok("mod", "install", "--from", src)
	d.ok("mod", "uninstall")
	if _, err := os.Lstat(d.installed()); err == nil {
		t.Fatal("the mod is still there")
	}

	d.ok("mod", "install", "--from", src, "--link")
	d.ok("mod", "uninstall")
	if _, err := os.Lstat(d.installed()); err == nil {
		t.Fatal("the link is still there")
	}
	if _, err := os.Stat(filepath.Join(src, "main.js")); err != nil {
		t.Fatal("uninstalling a link removed the source:", err)
	}
}

func TestModUninstallTakesThePanelOutOfLayouts(t *testing.T) {
	d := newDist(t)
	d.ok("mod", "install", "--from", modFolder(t, "maestro"))
	layouts := filepath.Join(filepath.Dir(filepath.Dir(d.installed())), "layouts")
	docked := `{
  "name": "Shepherd",
  "root": { "type": "row", "children": [
    { "id": "spaces", "type": "block", "content": { "mod": "spaces" } },
    { "id": "side", "type": "stack", "active": "m1", "children": [
      { "id": "m1", "type": "block", "content": { "mod": "maestro", "props": { "hub": "x" } } },
      { "id": "files", "type": "block", "content": { "mod": "files" } } ] },
    { "id": "m2", "type": "block", "size": { "px": 320 }, "content": { "mod": "maestro" } } ] },
  "floating": [ { "id": "m3", "content": { "mod": "maestro" }, "edge": "left" } ]
}`
	clean := `{"root":{"type":"block","content":{"mod":"maestro-notes"}}}`
	write(t, filepath.Join(layouts, "Shepherd.json"), docked, 0o644)
	write(t, filepath.Join(layouts, ".state", "Shepherd.json"), `{"file":`+docked+`}`, 0o644)
	write(t, filepath.Join(layouts, "Plain.json"), clean, 0o644)
	write(t, filepath.Join(layouts, "notes.txt"), `"mod": "maestro"`, 0o644)

	out := d.ok("mod", "uninstall")
	if !strings.Contains(out, "Took the maestro panel out of layout Shepherd.") {
		t.Fatalf("uninstall said %q", out)
	}
	for _, f := range []string{"Shepherd.json", filepath.Join(".state", "Shepherd.json")} {
		got := read(t, filepath.Join(layouts, f))
		if strings.Contains(got, `"maestro"`) || strings.Contains(got, `"active"`) || !strings.Contains(got, `"files"`) || !strings.Contains(got, `"spaces"`) {
			t.Fatalf("%s = %s", f, got)
		}
		if strings.Index(got, `"name"`) > strings.Index(got, `"root"`) {
			t.Fatalf("%s lost its key order: %s", f, got)
		}
	}
	if got := read(t, filepath.Join(layouts, "Plain.json")); got != clean {
		t.Fatalf("a layout without the panel changed: %s", got)
	}
	if got := read(t, filepath.Join(layouts, "notes.txt")); got != `"mod": "maestro"` {
		t.Fatalf("a file that is not a layout changed: %s", got)
	}

	// A block left behind by an older uninstall is taken out too.
	write(t, filepath.Join(layouts, "Shepherd.json"), docked, 0o644)
	if out := d.ok("mod", "uninstall"); !strings.Contains(out, "No Maestro mod") || !strings.Contains(out, "layout Shepherd") {
		t.Fatalf("second uninstall said %q", out)
	}
}

func TestModUsage(t *testing.T) {
	d := newDist(t)
	d.fails("usage: baton mod", "mod")
	d.fails("usage: baton mod", "mod", "upgrade")
	d.fails(`unexpected argument "x"`, "mod", "install", "x")
}

const remoteTmp = ".local/bin/baton.maestro-new"
