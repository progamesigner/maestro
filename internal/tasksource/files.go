package tasksource

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

const (
	maxMarkdownFiles     = 4096
	maxMarkdownFileBytes = 1 << 20
	maxMarkdownBytes     = 16 << 20
	maxMarkdownEntries   = 16384
)

// ReadMarkdown reads a single file or a directory tree without following links.
func ReadMarkdown(path string) ([]Item, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, fmt.Errorf("select a clean absolute Markdown path")
	}
	root, err := os.OpenRoot("/")
	if err != nil {
		return nil, err
	}
	defer root.Close()
	tree := markdownTree{docs: make(map[string]string)}
	if err := tree.read(root, strings.TrimPrefix(path, "/"), "", 0); err != nil {
		return nil, err
	}
	return Parse(tree.docs)
}

type markdownTree struct {
	docs           map[string]string
	entries, bytes int
}

func (t *markdownTree) read(root *os.Root, target, rel string, depth int) error {
	if depth > 128 {
		return fmt.Errorf("Markdown path too deep")
	}
	name, rest, ancestor := strings.Cut(target, "/")
	if name == "" {
		name = "."
	}
	info, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing symlink %q", filepath.Join(root.Name(), name))
	}
	if info.IsDir() {
		dir, err := root.OpenRoot(name)
		if err != nil {
			return err
		}
		defer dir.Close()
		actual, err := dir.Stat(".")
		if err != nil || !os.SameFile(info, actual) {
			return fmt.Errorf("directory %q changed during read", dir.Name())
		}
		if ancestor {
			return t.read(dir, rest, "", depth+1)
		}
		f, err := dir.Open(".")
		if err != nil {
			return err
		}
		names, err := f.Readdirnames(maxMarkdownEntries - t.entries + 1)
		f.Close()
		if err != nil && err != io.EOF {
			return err
		}
		t.entries += len(names)
		if t.entries > maxMarkdownEntries {
			return fmt.Errorf("too many Markdown directory entries (limit %d)", maxMarkdownEntries)
		}
		slices.Sort(names)
		for _, child := range names {
			if err := t.read(dir, child, filepath.Join(rel, child), depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if ancestor {
		return fmt.Errorf("%q is not a directory", name)
	}
	if rel != "" && !strings.HasSuffix(name, ".md") {
		return nil
	}
	if !info.Mode().IsRegular() || !strings.HasSuffix(name, ".md") {
		return fmt.Errorf("select a regular .md file or folder")
	}
	if rel == "" {
		rel = name
	}
	if len(t.docs) >= maxMarkdownFiles {
		return fmt.Errorf("too many Markdown files (limit %d)", maxMarkdownFiles)
	}
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return fmt.Errorf("file %q changed during read", rel)
	}
	limit := min(maxMarkdownFileBytes, maxMarkdownBytes-t.bytes)
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return err
	}
	if len(data) > limit {
		return fmt.Errorf("%q exceeds Markdown size limit", rel)
	}
	t.bytes += len(data)
	t.docs[rel] = string(data)
	return nil
}
