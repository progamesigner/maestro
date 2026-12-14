package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// undockAll takes the mod's blocks out of herdr-app's layouts; a missing mod can drop a layout.
func (r *runner) undockAll(dst string) error {
	mod := filepath.Base(dst)
	layouts := filepath.Join(filepath.Dir(filepath.Dir(dst)), "layouts")
	for _, dir := range []string{layouts, filepath.Join(layouts, ".state")} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
		for _, f := range files {
			changed, err := undockFile(f, mod)
			if err != nil {
				return err
			}
			if changed && dir == layouts {
				fmt.Fprintf(r.Stdout, "Took the %s panel out of layout %s.\n", mod, strings.TrimSuffix(filepath.Base(f), ".json"))
			}
		}
	}
	return nil
}

func undockFile(f, mod string) (bool, error) {
	b, err := os.ReadFile(f)
	if err != nil || !json.Valid(b) {
		return false, nil // not a layout we can read; leave it alone
	}
	u := undocker{mod: mod, gone: map[string]bool{}}
	out := u.strip(b)
	if !u.changed {
		return false, nil
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, out, "", "  "); err != nil {
		return false, err
	}
	buf.WriteByte('\n')
	fi, err := os.Stat(f)
	if err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(f), ".maestro-undock-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	if err := os.Chmod(tmp.Name(), fi.Mode().Perm()); err != nil {
		return false, err
	}
	return true, os.Rename(tmp.Name(), f)
}

type undocker struct {
	mod     string
	gone    map[string]bool // ids of the blocks taken out
	changed bool
}

// strip returns raw without the mod's blocks, keeping the order of every object's keys.
func (u *undocker) strip(raw json.RawMessage) json.RawMessage {
	raw = bytes.TrimSpace(raw)
	switch {
	case len(raw) > 0 && raw[0] == '[':
		var items []json.RawMessage
		if json.Unmarshal(raw, &items) != nil {
			return raw
		}
		return u.join('[', ']', items, nil)
	case len(raw) > 0 && raw[0] == '{':
		keys, vals := objectFields(raw)
		if keys == nil {
			return raw
		}
		for i, k := range keys {
			if k == "children" || k == "floating" {
				vals[i] = u.dropBlocks(vals[i])
			} else {
				vals[i] = u.strip(vals[i])
			}
		}
		var kept []json.RawMessage
		var names []string
		for i, k := range keys {
			var active string
			if k == "active" && json.Unmarshal(vals[i], &active) == nil && u.gone[active] {
				continue // a stack must not stay on a block that is gone
			}
			names = append(names, k)
			kept = append(kept, vals[i])
		}
		return u.join('{', '}', kept, names)
	}
	return raw
}

func (u *undocker) dropBlocks(raw json.RawMessage) json.RawMessage {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return u.strip(raw)
	}
	var kept []json.RawMessage
	for _, it := range items {
		var b struct {
			ID      string `json:"id"`
			Content struct {
				Mod string `json:"mod"`
			} `json:"content"`
		}
		if json.Unmarshal(it, &b) == nil && b.Content.Mod == u.mod {
			u.gone[b.ID], u.changed = true, true
			continue
		}
		kept = append(kept, it)
	}
	return u.join('[', ']', kept, nil)
}

// join writes items between open and close: after their keys if names is set, else stripped.
func (u *undocker) join(open, close byte, items []json.RawMessage, names []string) json.RawMessage {
	var b bytes.Buffer
	b.WriteByte(open)
	for i, it := range items {
		if i > 0 {
			b.WriteByte(',')
		}
		if names != nil {
			k, _ := json.Marshal(names[i])
			b.Write(k)
			b.WriteByte(':')
			b.Write(it)
		} else {
			b.Write(u.strip(it))
		}
	}
	b.WriteByte(close)
	return b.Bytes()
}

// objectFields returns the keys of a JSON object in order, with their values.
func objectFields(raw json.RawMessage) ([]string, []json.RawMessage) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, nil
	}
	keys, vals := []string{}, []json.RawMessage{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, nil
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, nil
		}
		keys, vals = append(keys, t.(string)), append(vals, v)
	}
	return keys, vals
}
