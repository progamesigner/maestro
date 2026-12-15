package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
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
	s, err := newSchema(root)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// newSchema refuses a schema with a keyword, type or format this checker does not know, wherever it sits, so a
// rule on a branch no test reaches cannot pass silently.
func newSchema(root map[string]any) (*schema, error) {
	if err := lint(root, "#"); err != nil {
		return nil, err
	}
	return &schema{root: root}, nil
}

func lint(sc map[string]any, at string) error {
	for k, v := range sc {
		if !slices.Contains(rules, k) && !slices.Contains(annotations, k) {
			return fmt.Errorf("schema: keyword %s at %s is not supported by this checker", k, at)
		}
		var subs map[string]any
		switch k {
		case "$defs", "properties":
			subs, _ = v.(map[string]any)
		case "items":
			subs = map[string]any{"": v}
		case "oneOf":
			subs = map[string]any{}
			for i, x := range asList(v) {
				subs[fmt.Sprint(i)] = x
			}
		case "type":
			types := asList(v)
			if t, ok := v.(string); ok {
				types = []any{t}
			}
			for _, t := range types {
				if t, _ := t.(string); !slices.Contains([]string{"null", "boolean", "string", "object", "array", "number", "integer"}, t) {
					return fmt.Errorf("schema: type %v at %s is not supported by this checker", t, at)
				}
			}
		case "format":
			if v != "date-time" {
				return fmt.Errorf("schema: format %v at %s is not supported by this checker", v, at)
			}
		}
		for name, sub := range subs {
			m, ok := sub.(map[string]any)
			if !ok {
				return fmt.Errorf("schema: %s/%s/%s is not a schema", at, k, name)
			}
			if err := lint(m, at+"/"+k+"/"+name); err != nil {
				return err
			}
		}
	}
	return nil
}

// check validates doc, raw JSON, against the definition at ref ("#" or "#/$defs/name"). It returns every problem.
func (s *schema) check(ref string, doc []byte) []string {
	d := json.NewDecoder(bytes.NewReader(doc))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return []string{"not JSON: " + err.Error()}
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return []string{"not JSON: more after the first value"}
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
		if _, ok := sc["format"]; ok {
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
	case "integer": // by value, as JSON Schema says: 1.0 and 1e0 are integers
		f, ok := num(v)
		return ok && f == math.Trunc(f)
	}
	return false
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
	player := func(m map[string]any) map[string]any { return m["players"].([]any)[0].(map[string]any) }
	for name, doc := range map[string][]byte{
		"posts null":            mutate(func(m map[string]any) { m["posts"] = nil }),
		"v 1":                   mutate(func(m map[string]any) { m["v"] = 1 }),
		"unknown status":        mutate(func(m map[string]any) { player(m)["status"] = "sleeping" }),
		"missing key":           mutate(func(m map[string]any) { delete(player(m), "undelivered") }),
		"extra key":             mutate(func(m map[string]any) { player(m)["mood"] = "fine" }),
		"fractional task":       mutate(func(m map[string]any) { player(m)["task"] = 1.5 }),
		"local time":            mutate(func(m map[string]any) { m["ensemble"].(map[string]any)["created"] = "2026-12-13T10:00:00+08:00" }),
		"not a time":            mutate(func(m map[string]any) { m["ensemble"].(map[string]any)["created"] = "yesterday" }),
		"no ensemble but posts": mutate(func(m map[string]any) { m["ensemble"] = nil }),
		"need of no type":       mutate(func(m map[string]any) { m["needs_you"] = []any{map[string]any{"type": "lunch"}} }),
		"blocked need lacks":    mutate(func(m map[string]any) { m["needs_you"] = []any{map[string]any{"type": "blocked", "player": "qa"}} }),
	} {
		if bad := s.check("#", doc); len(bad) == 0 {
			t.Errorf("%s passed", name)
		}
	}
	if len(snap) == 0 {
		t.Fatal("golden is empty")
	}
}

// testdata/schema-cases.json holds cases both checkers must judge alike; mod/test/contract.test.js runs them too.
func TestSchemaCheckersAgree(t *testing.T) {
	s := loadSchema(t)
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "schema-cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name, Ref, Doc string
		OK             bool
	}
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		if bad := s.check(c.Ref, []byte(c.Doc)); (len(bad) == 0) != c.OK {
			t.Errorf("%s: %s against %s: %v, want ok %v", c.Name, c.Doc, c.Ref, bad, c.OK)
		}
	}
	// JSON.parse refuses these before the Node checker sees them; the Go checker must refuse them too.
	for _, doc := range []string{"[] garbage", "[] []", `{"checks":[]} {}`} {
		if bad := s.check("#/$defs/tasks", []byte(doc)); len(bad) == 0 {
			t.Errorf("%q passed", doc)
		}
	}
	// A rule the checker does not know fails at load, even where no data reaches it.
	for _, root := range []string{
		`{"$defs":{"t":{"type":"array","items":{"properties":{"x":{"maxLength":0}}}}}}`,
		`{"$defs":{"t":{"oneOf":[{"type":"string","format":"email"}]}}}`,
		`{"$defs":{"t":{"type":"int"}}}`,
	} {
		var m map[string]any
		json.Unmarshal([]byte(root), &m)
		if _, err := newSchema(m); err == nil {
			t.Errorf("%s loaded", root)
		}
	}
}
