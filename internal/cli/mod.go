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
func (r *runner) modSource(from string) (string, error) {
	if from != "" {
		if !isMaestro(from) {
			return "", fmt.Errorf("%s is not a Maestro mod (no mod.json named maestro)", from)
		}
		return filepath.Abs(from)
	}
	var tried []string
	if r.Executable != "" {
		tried = append(tried, filepath.Dir(filepath.Dir(r.Executable)))
	}
	if top, err := r.Git(r.ctx, "rev-parse", "--show-toplevel"); err == nil && strings.TrimSpace(top) != "" {
		tried = append(tried, filepath.Join(strings.TrimSpace(top), "mod"))
	}
	for _, d := range tried {
		if isMaestro(d) {
			return filepath.Abs(d)
		}
	}
	return "", errors.New("cannot find the Maestro mod folder; run baton from the repository or pass --from DIR")
}

// buildName is the file name of the baton build for one platform.
func buildName(goos, goarch string) string { return "baton-" + goos + "-" + goarch }

func (r *runner) modInstall(src, dst string, link bool) error {
	if err := checkReplaceable(dst); err != nil {
		return err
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
	if err := swapIn(tmp, dst); err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "Installed the Maestro mod at %s (baton from %s).\n", dst, from)
	return nil
}

// checkReplaceable refuses to replace anything at dst but a Maestro mod.
func checkReplaceable(dst string) error {
	if _, err := os.Lstat(dst); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if !isMaestro(dst) {
		return fmt.Errorf("%s exists and is not a Maestro mod; baton leaves it alone", dst)
	}
	return nil
}

// localBuild is the baton for this machine: the build in the mod's bin/, else this baton.
func (r *runner) localBuild(src string) (string, error) {
	p := filepath.Join(src, "bin", buildName(runtime.GOOS, runtime.GOARCH))
	if _, err := os.Stat(p); err == nil {
		return p, nil
	}
	if r.Executable == "" {
		return "", fmt.Errorf("no %s build in %s", buildName(runtime.GOOS, runtime.GOARCH), filepath.Dir(p))
	}
	return r.Executable, nil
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
	if fi, err := os.Lstat(dst); err == nil {
		if si, err := os.Stat(src); err == nil && os.SameFile(fi, si) {
			return fmt.Errorf("%s is the mod folder itself; cannot link it to itself", dst)
		}
		if err := os.RemoveAll(dst); err != nil {
			return err
		}
	}
	if err := os.Symlink(src, dst); err != nil {
		return err
	}
	bin := filepath.Join(src, "bin", "baton")
	name := buildName(runtime.GOOS, runtime.GOARCH)
	if _, err := os.Stat(filepath.Join(src, "bin", name)); err == nil {
		// A relative link follows each new `make` without reinstalling.
		os.Remove(bin)
		if err := os.Symlink(name, bin); err != nil {
			return err
		}
	} else if err := installBin(r.Executable, bin); err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "Linked %s to %s.\n", dst, src)
	return nil
}

func (r *runner) modUninstall(dst string) error {
	if _, err := os.Lstat(dst); errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(r.Stdout, "No Maestro mod at %s.\n", dst)
		return nil
	}
	if !isMaestro(dst) {
		return fmt.Errorf("%s is not a Maestro mod; baton leaves it alone", dst)
	}
	// A linked mod loses only its link; the folder it points to stays.
	if err := os.RemoveAll(dst); err != nil {
		return err
	}
	fmt.Fprintf(r.Stdout, "Removed the Maestro mod at %s.\n", dst)
	return nil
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
