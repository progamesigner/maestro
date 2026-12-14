package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func init() { offline["mod"] = (*runner).mod }

func (r *runner) mod(args []string) error {
	if len(args) == 0 || (args[0] != "install" && args[0] != "uninstall") {
		return errors.New("usage: baton mod install [--dir DIR] [--link] [--from MOD] | baton mod uninstall [--dir DIR]")
	}
	fs := flag.NewFlagSet("baton mod "+args[0], flag.ContinueOnError)
	fs.SetOutput(r.Stderr)
	dir := fs.String("dir", "", "where the mod goes (default ~/.config/herdr-app/mods/maestro)")
	link := fs.Bool("link", false, "symlink the mod folder instead of copying it, for development")
	from := fs.String("from", "", "the mod folder to install (default: next to this baton, or mod/ in this repository)")
	pos, err := parse(fs, args[1:])
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return fmt.Errorf("unexpected argument %q", pos[0])
	}
	dst := *dir
	if dst == "" {
		if dst, err = r.modDir(); err != nil {
			return err
		}
	}
	if dst, err = filepath.Abs(dst); err != nil {
		return err
	}
	if args[0] == "uninstall" {
		return r.modUninstall(dst)
	}
	src, err := r.modSource(*from)
	if err != nil {
		return err
	}
	return r.modInstall(src, dst, *link)
}

// modDir is where herdr-app looks for the Maestro mod.
func (r *runner) modDir() (string, error) {
	base := r.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home := r.Getenv("HOME")
		if home == "" {
			return "", errors.New("HOME is not set; pass --dir")
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "herdr-app", "mods", "maestro"), nil
}

// isMaestro reports whether dir holds a mod.json naming the maestro mod.
func isMaestro(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, "mod.json"))
	if err != nil {
		return false
	}
	var m struct {
		Name string `json:"name"`
	}
	return json.Unmarshal(b, &m) == nil && m.Name == "maestro"
}

// modSource finds the mod folder: --from, the folder above this baton's bin/, or mod/ in the repository.
// The result has its symlinks resolved, so a linked install leads back to the checkout.
func (r *runner) modSource(from string) (string, error) {
	if from != "" {
		if !isMaestro(from) {
			return "", fmt.Errorf("%s is not a Maestro mod (no mod.json named maestro)", from)
		}
		return realDir(from)
	}
	var tried []string
	if exe := r.exe(); exe != "" {
		tried = append(tried, filepath.Dir(filepath.Dir(exe)))
	}
	if top, err := r.Git(r.ctx, "rev-parse", "--show-toplevel"); err == nil && strings.TrimSpace(top) != "" {
		tried = append(tried, filepath.Join(strings.TrimSpace(top), "mod"))
	}
	for _, d := range tried {
		// An installed copy is not a source; the repository's mod/ comes next.
		if isMaestro(d) && !fileExists(filepath.Join(d, installedMarker)) {
			return realDir(d)
		}
	}
	return "", errors.New("cannot find the Maestro mod folder; run baton from the repository or pass --from DIR")
}

func realDir(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

func resolves(link, dir string) bool {
	target, err := filepath.EvalSymlinks(link)
	return err == nil && target == dir
}

// exe is this baton's path, or "" when it is unknown or not absolute.
func (r *runner) exe() string {
	if filepath.IsAbs(r.Executable) {
		return r.Executable
	}
	return ""
}

// location is p with the symlinks in its folders resolved; p itself may be a link or missing.
func location(p string) string {
	dir := filepath.Dir(p)
	if d, err := filepath.EvalSymlinks(dir); err == nil {
		return filepath.Join(d, filepath.Base(p))
	}
	if dir == p {
		return p
	}
	return filepath.Join(location(dir), filepath.Base(p))
}

// within reports whether p is dir or lies inside it.
func within(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// buildName is the file name of the baton build for one platform.
func buildName(goos, goarch string) string { return "baton-" + goos + "-" + goarch }

func (r *runner) modInstall(src, dst string, link bool) error {
	if _, err := installed(dst); err != nil {
		return err
	}
	if link {
		if fi, err := os.Lstat(dst); err == nil && fi.Mode()&fs.ModeSymlink != 0 && resolves(dst, src) {
			if err := r.linkBin(src); err != nil {
				return err
			}
			fmt.Fprintf(r.Stdout, "%s already links to %s; refreshed bin/baton.\n", dst, src)
			return nil
		}
	}
	if loc := location(dst); within(loc, src) || within(src, loc) {
		return fmt.Errorf("cannot install %s into %s: one is inside the other", src, dst)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if link {
		return r.modLink(src, dst)
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dst), ".maestro-install-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	if err := copyTree(src, tmp); err != nil {
		return err
	}
	from, err := r.localBuild(src)
	if err != nil {
		return err
	}
	if err := installBin(from, filepath.Join(tmp, "bin", "baton")); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(tmp, installedMarker), []byte("Installed by baton mod install.\n"), 0o644); err != nil {
		return err
	}
	if err := swapIn(tmp, dst); err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "Installed the Maestro mod at %s (baton from %s).\n", dst, from)
	return nil
}

// installedMarker marks a folder that mod install copied, so a source checkout's mod/ is never replaced.
const installedMarker = ".maestro-installed"

// installed reports whether something is at dst, and refuses anything that baton did not put there:
// a copy carrying the marker, a link to a Maestro mod, or a dangling link, whose removal loses nothing.
func installed(dst string) (bool, error) {
	fi, err := os.Lstat(dst)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		if _, err := os.Stat(dst); err != nil || isMaestro(dst) {
			return true, nil
		}
	} else if fi.IsDir() && isMaestro(dst) && fileExists(filepath.Join(dst, installedMarker)) {
		return true, nil
	}
	return false, fmt.Errorf("%s is not a Maestro mod that baton installed; baton leaves it alone", dst)
}

// localBuild is the baton for this machine: the build in the mod's bin/, else this baton.
func (r *runner) localBuild(src string) (string, error) {
	p := filepath.Join(src, "bin", buildName(runtime.GOOS, runtime.GOARCH))
	if fileExists(p) {
		return p, nil
	}
	if r.exe() == "" {
		return "", fmt.Errorf("no %s build in %s", buildName(runtime.GOOS, runtime.GOARCH), filepath.Dir(p))
	}
	return r.exe(), nil
}

// swapIn replaces dst with the folder tmp, putting the old dst back if that fails.
func swapIn(tmp, dst string) error {
	old := tmp + "-old"
	_, err := os.Lstat(dst)
	had := err == nil
	if had {
		if err := os.Rename(dst, old); err != nil {
			return err
		}
	}
	if err := os.Rename(tmp, dst); err != nil {
		if had {
			os.Rename(old, dst)
		}
		return err
	}
	if had {
		return os.RemoveAll(old)
	}
	return nil
}

func (r *runner) modLink(src, dst string) error {
	if err := removeInstalled(dst); err != nil {
		return err
	}
	if err := os.Symlink(src, dst); err != nil {
		return err
	}
	if err := r.linkBin(src); err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "Linked %s to %s.\n", dst, src)
	return nil
}

// linkBin points the source's bin/baton at this machine's build, or copies this baton there.
func (r *runner) linkBin(src string) error {
	bin := filepath.Join(src, "bin", "baton")
	name := buildName(runtime.GOOS, runtime.GOARCH)
	if fileExists(filepath.Join(src, "bin", name)) {
		// A relative link follows each new `make` without reinstalling.
		os.Remove(bin)
		return os.Symlink(name, bin)
	}
	if r.exe() == "" {
		return fmt.Errorf("no %s build in %s", name, filepath.Dir(bin))
	}
	return installBin(r.exe(), bin)
}

// removeInstalled removes what installed accepted: a link only as a link, never what it points to.
func removeInstalled(dst string) error {
	fi, err := os.Lstat(dst)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		return os.Remove(dst)
	}
	return os.RemoveAll(dst)
}

func (r *runner) modUninstall(dst string) error {
	there, err := installed(dst)
	if err != nil {
		return err
	}
	if !there {
		fmt.Fprintf(r.Stdout, "No Maestro mod at %s.\n", dst)
		return r.undockAll(dst)
	}
	if err := removeInstalled(dst); err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "Removed the Maestro mod at %s.\n", dst)
	return r.undockAll(dst)
}

// copyTree copies files, folders and links from src into dst, except bin/baton, which install writes.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil || rel == "." {
			return err
		}
		if rel == filepath.Join("bin", "baton") {
			return nil
		}
		to := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(to, 0o755)
		case d.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(target, to)
		case d.Type().IsRegular():
			return copyFile(p, to)
		}
		return nil
	})
}

// installBin copies a baton build to to and makes it executable.
func installBin(from, to string) error {
	if err := copyFile(from, to); err != nil {
		return err
	}
	return os.Chmod(to, 0o755)
}

// copyFile copies one file through a temporary name, so a running copy of to is never half-written.
func copyFile(from, to string) error {
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	fi, err := os.Stat(from)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	tmp := to + ".maestro-new"
	if err := os.WriteFile(tmp, b, fi.Mode().Perm()); err != nil {
		return err
	}
	if err := os.Chmod(tmp, fi.Mode().Perm()); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, to); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("install %s: %w", to, err)
	}
	return nil
}
func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}
