package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// schema checks JSON against the subset of JSON Schema 2020-12 that docs/snapshot.schema.json uses. It refuses
// any other keyword, so a keyword it does not know never passes silently. mod/test/schema.js is its twin.
type schema struct {
	root map[string]any
}

// annotations carry no rule.
var annotations = []string{"$schema", "$id", "$defs", "title", "description", "$comment"}

var rules = []string{"$ref", "type", "const", "enum", "properties", "required", "additionalProperties", "items",
	"minItems", "maxItems", "minimum", "maximum", "minLength", "pattern", "format", "oneOf"}

func loadSchema(t *testing.T) *schema {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "snapshot.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(b, &root); err != nil {
		t.Fatal(err)
	}
	return &schema{root: root}
}

// check validates doc, raw JSON, against the definition at ref ("#" or "#/$defs/name"). It returns every problem.
func (s *schema) check(ref string, doc []byte) []string {
	d := json.NewDecoder(bytes.NewReader(doc))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return []string{"not JSON: " + err.Error()}
	}
	var bad []string
	s.walk(map[string]any{"$ref": ref}, v, "$", &bad)
	return bad
}

func (s *schema) resolve(ref string) map[string]any {
	if ref == "#" {
		return s.root
	}
	name, ok := strings.CutPrefix(ref, "#/$defs/")
	def, _ := s.root["$defs"].(map[string]any)[name].(map[string]any)
	if !ok || def == nil {
		panic("schema: unknown $ref " + ref)
	}
	return def
}

func (s *schema) walk(sc map[string]any, v any, at string, bad *[]string) {
	fail := func(format string, args ...any) { *bad = append(*bad, at+": "+fmt.Sprintf(format, args...)) }
	for k := range sc {
		if !slices.Contains(rules, k) && !slices.Contains(annotations, k) {
			panic("schema: keyword " + k + " at " + at + " is not supported by this checker")
		}
	}
	if ref, ok := sc["$ref"].(string); ok {
		s.walk(s.resolve(ref), v, at, bad)
	}
	if t, ok := sc["type"]; ok {
		var types []string
		switch t := t.(type) {
		case string:
			types = []string{t}
		case []any:
			for _, x := range t {
				types = append(types, x.(string))
			}
		}
		if !slices.ContainsFunc(types, func(t string) bool { return isType(v, t) }) {
			fail("want %s, got %s", strings.Join(types, " or "), short(v))
			return
		}
	}
	if c, ok := sc["const"]; ok && !same(c, v) {
		fail("want %s, got %s", short(c), short(v))
	}
	if e, ok := sc["enum"].([]any); ok && !slices.ContainsFunc(e, func(x any) bool { return same(x, v) }) {
		fail("%s is not one of %s", short(v), short(e))
	}
	if obj, ok := v.(map[string]any); ok {
		props, _ := sc["properties"].(map[string]any)
		for _, r := range asList(sc["required"]) {
			if _, ok := obj[r.(string)]; !ok {
				fail("missing %q", r)
			}
		}
		for k, x := range obj {
			if p, ok := props[k].(map[string]any); ok {
				s.walk(p, x, at+"."+k, bad)
			} else if sc["additionalProperties"] == false {
				fail("unexpected key %q", k)
			}
		}
	}
	if arr, ok := v.([]any); ok {
		if n, ok := num(sc["minItems"]); ok && float64(len(arr)) < n {
			fail("%d items, want at least %v", len(arr), n)
		}
		if n, ok := num(sc["maxItems"]); ok && float64(len(arr)) > n {
			fail("%d items, want at most %v", len(arr), n)
		}
		if it, ok := sc["items"].(map[string]any); ok {
			for i, x := range arr {
				s.walk(it, x, fmt.Sprintf("%s[%d]", at, i), bad)
			}
		}
	}
	if x, ok := num(v); ok {
		if n, ok := num(sc["minimum"]); ok && x < n {
			fail("%v is below %v", x, n)
		}
		if n, ok := num(sc["maximum"]); ok && x > n {
			fail("%v is above %v", x, n)
		}
	}
	if str, ok := v.(string); ok {
		if n, ok := num(sc["minLength"]); ok && float64(len([]rune(str))) < n {
			fail("%q is shorter than %v", str, n)
		}
		if p, ok := sc["pattern"].(string); ok && !regexp.MustCompile(p).MatchString(str) {
			fail("%q does not match %s", str, p)
		}
		if f, ok := sc["format"].(string); ok {
			if f != "date-time" {
				panic("schema: format " + f + " is not supported by this checker")
			}
			if _, err := time.Parse(time.RFC3339Nano, str); err != nil {
				fail("%q is not an RFC 3339 time", str)
			}
		}
	}
	if alts, ok := sc["oneOf"].([]any); ok {
		var passed int
		var why []string
		for i, a := range alts {
			var sub []string
			s.walk(a.(map[string]any), v, at, &sub)
			if len(sub) == 0 {
				passed++
			} else {
				why = append(why, fmt.Sprintf("#%d: %s", i, strings.Join(sub, "; ")))
			}
		}
		if passed != 1 {
			fail("matches %d of oneOf, want exactly 1 (%s)", passed, strings.Join(why, " | "))
		}
	}
}

func isType(v any, t string) bool {
	switch t {
	case "null":
		return v == nil
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "number":
		_, ok := num(v)
		return ok
	case "integer":
		n, ok := v.(json.Number)
		if !ok {
			f, ok := v.(float64)
			return ok && f == float64(int64(f))
		}
		_, err := n.Int64()
		return err == nil
	}
	panic("schema: type " + t + " is not supported by this checker")
}

func num(v any) (float64, bool) {
	switch v := v.(type) {
	case json.Number:
		f, err := v.Float64()
		return f, err == nil
	case float64:
		return v, true
	}
	return 0, false
}

func asList(v any) []any { l, _ := v.([]any); return l }

// same compares JSON values, numbers by value.
func same(a, b any) bool {
	if x, ok := num(a); ok {
		y, ok := num(b)
		return ok && x == y
	}
	return fmt.Sprint(a) == fmt.Sprint(b) && isType(b, kind(a))
}

func kind(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case string:
		return "string"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	}
	return "number"
}

func short(v any) string {
	b, _ := json.Marshal(v)
	if len(b) > 80 {
		return string(b[:77]) + "..."
	}
	return string(b)
}

func TestSchemaCheckerCatchesWhatTheSchemaForbids(t *testing.T) {
	s := loadSchema(t)
	golden, err := os.ReadFile(filepath.Join("..", "..", "testdata", "snapshot.json"))
	if err != nil {
		t.Fatal(err)
	}
	if bad := s.check("#", golden); len(bad) > 0 {
		t.Fatalf("golden snapshot: %v", bad)
	}
	var snap map[string]any
	json.Unmarshal(golden, &snap)
	mutate := func(f func(m map[string]any)) []byte {
		var c map[string]any
		json.Unmarshal(golden, &c)
		f(c)
		b, _ := json.Marshal(c)
		return b
	}
	member := func(m map[string]any) map[string]any { return m["members"].([]any)[0].(map[string]any) }
	for name, doc := range map[string][]byte{
		"posts null":         mutate(func(m map[string]any) { m["posts"] = nil }),
		"v 2":                mutate(func(m map[string]any) { m["v"] = 2 }),
		"unknown status":     mutate(func(m map[string]any) { member(m)["status"] = "sleeping" }),
		"missing key":        mutate(func(m map[string]any) { delete(member(m), "undelivered") }),
		"extra key":          mutate(func(m map[string]any) { member(m)["mood"] = "fine" }),
		"fractional task":    mutate(func(m map[string]any) { member(m)["task"] = 1.5 }),
		"local time":         mutate(func(m map[string]any) { m["crew"].(map[string]any)["created"] = "2026-12-13T10:00:00+08:00" }),
		"not a time":         mutate(func(m map[string]any) { m["crew"].(map[string]any)["created"] = "yesterday" }),
		"no crew but posts":  mutate(func(m map[string]any) { m["crew"] = nil }),
		"need of no type":    mutate(func(m map[string]any) { m["needs_you"] = []any{map[string]any{"type": "lunch"}} }),
		"blocked need lacks": mutate(func(m map[string]any) { m["needs_you"] = []any{map[string]any{"type": "blocked", "member": "qa"}} }),
	} {
		if bad := s.check("#", doc); len(bad) == 0 {
			t.Errorf("%s passed", name)
		}
	}
	if len(snap) == 0 {
		t.Fatal("golden is empty")
	}
}
