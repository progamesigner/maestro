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

// claudeHook adds or removes baton's PreToolUse hook in the repository's .claude/settings.local.json.
// It never writes settings.json, which a team usually commits.
func (r *runner) claudeHook(install bool) error {
	top, err := r.Git(r.ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	file := filepath.Join(strings.TrimSpace(top), ".claude", "settings.local.json")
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
	if !install && len(settings) == 0 {
		if err := os.Remove(file); err != nil {
			return err
		}
		fmt.Fprintf(r.Stdout, "Removed the Maestro hook and %s, which held nothing else.\n", file)
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(file, append(b, '\n'), 0o644); err != nil {
		return err
	}
	if install {
		fmt.Fprintf(r.Stdout, "Claude Code now checks leases before %s; the hook is in %s.\n", strings.ReplaceAll(claudeTools, "|", ", "), file)
	} else {
		fmt.Fprintf(r.Stdout, "Removed the Maestro hook from %s.\n", file)
	}
	return nil
}

type hookGroup struct {
	Matcher string    `json:"matcher"`
	Hooks   []hookCmd `json:"hooks"`
}

type hookCmd struct {
	Type    string `json:"type"`
	Command string `json:"command"`
}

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
	g, err := json.Marshal(hookGroup{Matcher: claudeTools, Hooks: []hookCmd{{Type: "command", Command: command}}})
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
			b, err := json.Marshal(g)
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
	rel, err := filepath.Rel(strings.TrimSpace(top), filepath.Join(real, rest))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, nil
	}
	return []string{filepath.ToSlash(rel)}, nil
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
	b, err := json.Marshal(v)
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
		k, err := json.Marshal(f.Key)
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
