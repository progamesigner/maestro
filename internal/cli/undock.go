package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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
	out := u.strip(b, false)
	if !u.changed {
		return false, nil
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, out, "", "  "); err != nil {
		return false, err
	}
	buf.WriteByte('\n')
	return true, writeAtomic(f, buf.Bytes())
}

type undocker struct {
	mod     string
	gone    map[string]bool // ids of the blocks taken out
	changed bool
}

// strip returns raw without the mod's blocks, keeping the order of every object's keys.
func (u *undocker) strip(raw json.RawMessage, blocks bool) json.RawMessage {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return raw
	}
	switch raw[0] {
	case '[':
		var items []json.RawMessage
		if json.Unmarshal(raw, &items) != nil {
			return raw
		}
		if blocks {
			items = slices.DeleteFunc(items, u.remove)
		}
		var buf bytes.Buffer
		buf.WriteByte('[')
		for i, item := range items {
			if i > 0 {
				buf.WriteByte(',')
			}
			buf.Write(u.strip(item, false))
		}
		buf.WriteByte(']')
		return buf.Bytes()
	case '{':
		var fields object
		if fields.UnmarshalJSON(raw) != nil {
			return raw
		}
		for i, f := range fields {
			fields[i].Val = u.strip(f.Val, f.Key == "children" || f.Key == "floating")
		}
		// The active key may precede the children it refers to.
		fields = slices.DeleteFunc(fields, func(f field) bool {
			var id string
			return f.Key == "active" && json.Unmarshal(f.Val, &id) == nil && u.gone[id]
		})
		out, _ := fields.MarshalJSON()
		return out
	}
	return raw
}

func (u *undocker) remove(item json.RawMessage) bool {
	var b struct {
		ID      string `json:"id"`
		Content struct {
			Mod string `json:"mod"`
		} `json:"content"`
	}
	if json.Unmarshal(item, &b) != nil || b.Content.Mod != u.mod {
		return false
	}
	u.gone[b.ID], u.changed = true, true
	return true
}
