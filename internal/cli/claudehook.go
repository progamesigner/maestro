package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// claudeTools are the Claude Code tools that change files, as a PreToolUse matcher.
const claudeTools = "Edit|Write|MultiEdit|NotebookEdit"

const toolCheck = " lease check --tool"

const localSettings = ".claude/settings.local.json"

// claudeHook adds or removes baton's PreToolUse hook in the repository's .claude/settings.local.json.
// It never writes settings.json, which a team usually commits.
func (r *runner) claudeHook(install bool) error {
	top, err := r.Git(r.ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	file := filepath.Join(strings.TrimSpace(top), filepath.FromSlash(localSettings))
	root, err := filepath.EvalSymlinks(strings.TrimSpace(top))
	if err != nil {
		return err
	}
	// A planted link could aim the hook at the person's global settings.
	if dest := settingsTarget(file); !within(dest, root) {
		return fmt.Errorf("%s leads to %s, outside the repository; baton writes only inside it", file, dest)
	}
	_, lerr := os.Lstat(file)
	created := errors.Is(lerr, os.ErrNotExist) // a dangling symlink is the user's file too
	old, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	settings := object{}
	if len(bytes.TrimSpace(old)) > 0 {
		if err := json.Unmarshal(old, &settings); err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
	}
	var changed bool
	if install {
		changed, err = addToolHook(&settings, shellQuote(r.Executable)+toolCheck)
	} else {
		changed, err = removeToolHook(&settings)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	if !changed {
		fmt.Fprintln(r.Stdout, "No Maestro Claude Code hook is installed.")
		return nil
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(settings); err != nil {
		return err
	}
	if err := writeAtomic(file, b.Bytes()); err != nil {
		return err
	}
	if !install {
		fmt.Fprintf(r.Stdout, "Removed the Maestro hook from %s.\n", file)
		return nil
	}
	fmt.Fprintf(r.Stdout, "Claude Code now checks leases before %s; the hook is in %s.\n", strings.ReplaceAll(claudeTools, "|", ", "), file)
	if created {
		if err := r.excludeSettings(strings.TrimSpace(top)); err != nil {
			fmt.Fprintf(r.Stdout, "Could not keep it out of git (%v); do not commit it, it holds the path to baton.\n", err)
		}
	}
	return nil
}

// excludeSettings keeps a settings.local.json that baton created out of git, as Claude Code does for its own.
func (r *runner) excludeSettings(top string) error {
	if _, err := r.Git(r.ctx, "-C", top, "check-ignore", "-q", localSettings); err == nil {
		return nil
	}
	p, err := r.Git(r.ctx, "-C", top, "rev-parse", "--path-format=absolute", "--git-path", "info/exclude")
	if err != nil {
		return err
	}
	exclude := strings.TrimSpace(p)
	line := "/" + localSettings + "\n"
	if old, err := os.ReadFile(exclude); err == nil && len(old) > 0 && !bytes.HasSuffix(old, []byte("\n")) {
		line = "\n" + line
	}
	if err := os.MkdirAll(filepath.Dir(exclude), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(exclude, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(line)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		fmt.Fprintf(r.Stdout, "Added /%s to %s so git ignores it.\n", localSettings, exclude)
	}
	return err
}

// settingsTarget is where a write to file lands, following a link to it or in its folders, even a dangling one.
func settingsTarget(file string) string {
	if real, err := filepath.EvalSymlinks(file); err == nil {
		return real
	}
	if link, err := os.Readlink(file); err == nil {
		if !filepath.IsAbs(link) {
			link = filepath.Join(filepath.Dir(file), link)
		}
		return location(link)
	}
	return location(file)
}

// writeAtomic replaces a file, or the file a symlink points at, by renaming a finished copy over it.
func writeAtomic(file string, data []byte) error {
	mode := os.FileMode(0o644)
	if real, err := filepath.EvalSymlinks(file); err == nil {
		file = real
		if info, err := os.Stat(file); err == nil {
			mode = info.Mode().Perm()
		}
	} else if link, err := os.Readlink(file); err == nil {
		// A link to a file that does not exist yet: create that file and keep the link.
		if !filepath.IsAbs(link) {
			link = filepath.Join(filepath.Dir(file), link)
		}
		file = link
	}
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".settings.local.json.*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
}

// marshal encodes JSON without escaping <, > and &, so the user's own strings come back as they wrote them.
func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), nil
}

type hookGroup struct {
	Matcher string    `json:"matcher"`
	Hooks   []hookCmd `json:"hooks"`
}

type hookCmd struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

// claudeHookTimeout, in seconds, outlasts leaseTimeout so baton can say why it let the edit through.
const claudeHookTimeout = 10

// addToolHook puts one baton entry under hooks.PreToolUse, replacing an earlier one so reinstalling stays idempotent.
func addToolHook(settings *object, command string) (bool, error) {
	if _, err := removeToolHook(settings); err != nil {
		return false, err
	}
	hooks := object{}
	if err := settings.get("hooks", &hooks); err != nil {
		return false, err
	}
	var pre []json.RawMessage
	if err := hooks.get("PreToolUse", &pre); err != nil {
		return false, err
	}
	g, err := marshal(hookGroup{Matcher: claudeTools, Hooks: []hookCmd{{Type: "command", Command: command, Timeout: claudeHookTimeout}}})
	if err != nil {
		return false, err
	}
	if err := hooks.set("PreToolUse", append(pre, g)); err != nil {
		return false, err
	}
	return true, settings.set("hooks", hooks)
}

// removeToolHook deletes baton's commands, then any group, event list or hooks object they leave empty.
// Groups and commands it did not add stay exactly as they were.
func removeToolHook(settings *object) (bool, error) {
	hooks := object{}
	if err := settings.get("hooks", &hooks); err != nil {
		return false, err
	}
	var pre []json.RawMessage
	if err := hooks.get("PreToolUse", &pre); err != nil {
		return false, err
	}
	changed := false
	var keep []json.RawMessage
	for _, raw := range pre {
		g := object{}
		var cmds []json.RawMessage
		if json.Unmarshal(raw, &g) != nil || g.get("hooks", &cmds) != nil {
			keep = append(keep, raw)
			continue
		}
		var left []json.RawMessage
		for _, c := range cmds {
			var h struct{ Command string }
			if json.Unmarshal(c, &h) == nil && strings.HasSuffix(h.Command, toolCheck) {
				continue
			}
			left = append(left, c)
		}
		switch {
		case len(left) == len(cmds):
			keep = append(keep, raw)
			continue
		case len(left) > 0:
			if err := g.set("hooks", left); err != nil {
				return false, err
			}
			b, err := marshal(g)
			if err != nil {
				return false, err
			}
			keep = append(keep, b)
		}
		changed = true
	}
	if !changed {
		return false, nil
	}
	if len(keep) > 0 {
		if err := hooks.set("PreToolUse", keep); err != nil {
			return false, err
		}
	} else {
		hooks.del("PreToolUse")
	}
	if len(hooks) > 0 {
		return true, settings.set("hooks", hooks)
	}
	settings.del("hooks")
	return true, nil
}

// toolPaths reads a Claude Code PreToolUse hook input and returns the file the tool would change, relative
// to the root of the repository that holds it. A file outside any repository yields nothing.
func (r *runner) toolPaths(in io.Reader) ([]string, error) {
	var input struct {
		Cwd       string `json:"cwd"`
		ToolInput struct {
			FilePath     string `json:"file_path"`
			NotebookPath string `json:"notebook_path"`
		} `json:"tool_input"`
	}
	if err := json.NewDecoder(in).Decode(&input); err != nil {
		return nil, fmt.Errorf("reading the hook input: %w", err)
	}
	p := input.ToolInput.FilePath
	if p == "" {
		p = input.ToolInput.NotebookPath
	}
	if p == "" {
		return nil, nil
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(input.Cwd, p)
	}
	// The file may not exist yet, so resolve symlinks on its nearest existing folder.
	dir, rest := filepath.Clean(p), ""
	for {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil, nil
		}
		rest, dir = filepath.Join(filepath.Base(dir), rest), parent
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	top, err := r.Git(r.ctx, "-C", real, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, nil // not in a git repository, so no lease applies
	}
	// Lease globs name paths in this project's repository, so a file in any other repository is not checked.
	project := r.Getenv("CLAUDE_PROJECT_DIR")
	if project == "" {
		project = input.Cwd
	}
	if project == "" {
		project = "."
	}
	if !r.sameRepo(real, project) {
		return nil, nil
	}
	rel, err := filepath.Rel(strings.TrimSpace(top), filepath.Join(real, rest))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, nil
	}
	return []string{filepath.ToSlash(rel)}, nil
}

// sameRepo reports whether two folders belong to one repository, counting its worktrees as the same.
func (r *runner) sameRepo(a, b string) bool {
	common := func(dir string) string {
		out, err := r.Git(r.ctx, "-C", dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
		if err != nil {
			return ""
		}
		p := strings.TrimSpace(out)
		if real, err := filepath.EvalSymlinks(p); err == nil {
			p = real
		}
		return p
	}
	ca := common(a)
	return ca != "" && ca == common(b)
}

// object is a JSON object that keeps its keys in order, so a merged settings file changes only what baton touched.
type object []field

type field struct {
	Key string
	Val json.RawMessage
}

func (o *object) get(key string, v any) error {
	for _, f := range *o {
		if f.Key == key {
			if err := json.Unmarshal(f.Val, v); err != nil {
				return fmt.Errorf("%q: %w", key, err)
			}
		}
	}
	return nil
}

func (o *object) set(key string, v any) error {
	b, err := marshal(v)
	if err != nil {
		return err
	}
	for i := range *o {
		if (*o)[i].Key == key {
			(*o)[i].Val = b
			return nil
		}
	}
	*o = append(*o, field{key, b})
	return nil
}

func (o *object) del(key string) {
	out := object{}
	for _, f := range *o {
		if f.Key != key {
			out = append(out, f)
		}
	}
	*o = out
}

func (o *object) UnmarshalJSON(b []byte) error {
	if string(bytes.TrimSpace(b)) == "null" {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(b))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return errors.New("not a JSON object")
	}
	*o = object{}
	for d.More() {
		t, err := d.Token()
		if err != nil {
			return err
		}
		var v json.RawMessage
		if err := d.Decode(&v); err != nil {
			return err
		}
		*o = append(*o, field{t.(string), v})
	}
	_, err := d.Token()
	return err
}

func (o object) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, f := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		k, err := marshal(f.Key)
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(f.Val)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}
