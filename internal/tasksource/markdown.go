package tasksource

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

const maxMarkdownTasks = 4096

// Parse accepts relative slash paths and returns parents and prerequisites first.
func Parse(docs map[string]string) ([]Item, error) {
	return parseMarkdown(docs, "")
}

func parseMarkdown(docs map[string]string, prefix string) ([]Item, error) {
	if len(docs) > maxMarkdownFiles {
		return nil, fmt.Errorf("too many Markdown files (limit %d)", maxMarkdownFiles)
	}
	var items []Item
	cards := make(map[string][]string)
	done := make(map[string]bool)
	total := 0
	for _, name := range slices.Sorted(maps.Keys(docs)) {
		if !fs.ValidPath(name) || strings.Contains(name, "\\") || strings.IndexFunc(name, unicode.IsControl) >= 0 || !strings.HasSuffix(name, ".md") || len(name) > 4096 {
			return nil, fmt.Errorf("invalid relative Markdown path %q", name)
		}
		doc := docs[name]
		total += len(doc)
		if len(doc) > maxMarkdownFileBytes || total > maxMarkdownBytes {
			return nil, fmt.Errorf("%q exceeds Markdown size limit", name)
		}
		if !utf8.ValidString(doc) || strings.ContainsRune(doc, 0) {
			return nil, fmt.Errorf("%q is not UTF-8 text", name)
		}
		doc = strings.TrimPrefix(strings.ReplaceAll(doc, "\r\n", "\n"), "\ufeff")
		card, body, closed, err := markdownCard(doc)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", name, err)
		}
		if closed || card.Title != "" {
			cards[path.Base(name)] = append(cards[path.Base(name)], name)
			done[name] = closed
			if !closed {
				card.ID = name
				items = append(items, card)
			}
		} else {
			items, err = checklist(items, name, body)
			if err != nil {
				return nil, err
			}
		}
		if len(items) > maxMarkdownTasks {
			return nil, fmt.Errorf("too many Markdown tasks (limit %d)", maxMarkdownTasks)
		}
	}
	return orderMarkdown(items, cards, done, prefix)
}

var checkbox = regexp.MustCompile(`^([ \t]*)(?:[-+*]|[0-9]+[.)])[ \t]+\[([ xX])\][ \t]+(.+)$`)

func checklist(items []Item, name, body string) ([]Item, error) {
	type level struct {
		indent int
		id     string
	}
	var stack []level
	fence := ""
	for line := range strings.SplitSeq(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(trimmed, fence) && strings.Trim(trimmed, fence[:1]) == "" {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(trimmed, "~~~") || strings.HasPrefix(trimmed, "```") {
			fence = trimmed[:len(trimmed)-len(strings.TrimLeft(trimmed, trimmed[:1]))]
			continue
		}
		m := checkbox.FindStringSubmatch(line)
		if m == nil {
			if trimmed != "" && line == strings.TrimLeft(line, " \t") {
				stack = nil
			}
			continue
		}
		indent := len(strings.ReplaceAll(m[1], "\t", "    "))
		for len(stack) > 0 && stack[len(stack)-1].indent >= indent {
			stack = stack[:len(stack)-1]
		}
		title := strings.TrimSpace(m[3])
		if m[2] != " " || title == "" {
			continue
		}
		if len(items) >= maxMarkdownTasks {
			return nil, fmt.Errorf("too many Markdown tasks (limit %d)", maxMarkdownTasks)
		}
		task := Item{ID: fmt.Sprintf("%s#%x", name, sha256.Sum256([]byte(title))), Title: title}
		if len(stack) > 0 {
			task.Parent = stack[len(stack)-1].id
		}
		stack = append(stack, level{indent, task.ID})
		items = append(items, task)
	}
	return items, nil
}

func markdownCard(doc string) (Item, string, bool, error) {
	first, rest, _ := strings.Cut(doc, "\n")
	if strings.TrimSpace(first) != "---" {
		return Item{}, doc, false, nil
	}
	var body string
	for {
		line, next, more := strings.Cut(rest, "\n")
		if strings.TrimSpace(line) == "---" && strings.HasPrefix(line, "---") {
			body = next
			break
		}
		if !more {
			return Item{}, "", false, fmt.Errorf("unterminated frontmatter")
		}
		rest = next
	}
	header := doc[len(first)+1 : len(doc)-len(rest)]
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(header), &node); err != nil {
		return Item{}, "", false, fmt.Errorf("invalid YAML frontmatter: %w", err)
	}
	if len(node.Content) == 0 {
		return Item{}, body, false, nil
	}
	root := node.Content[0]
	if root.Kind != yaml.MappingNode {
		return Item{}, "", false, fmt.Errorf("expected YAML frontmatter fields")
	}
	fields := map[string]*yaml.Node{}
	for i := 0; i < len(root.Content); i += 2 {
		key := strings.TrimPrefix(root.Content[i].Value, "project:board:")
		if key == "status" {
			key = "state"
		}
		if fields[key] != nil {
			return Item{}, "", false, fmt.Errorf("duplicate field %q", key)
		}
		fields[key] = root.Content[i+1]
	}
	state := ""
	if s := fields["state"]; s != nil {
		if s.Kind != yaml.ScalarNode || s.Tag != "!!str" || strings.TrimSpace(s.Value) == "" {
			return Item{}, "", false, fmt.Errorf("expected text for state")
		}
		state = strings.ToLower(strings.TrimSpace(s.Value))
	}
	switch state {
	case "done", "closed", "completed":
		return Item{}, "", true, nil
	case "dropped", "cancelled", "canceled", "archived":
		return Item{}, "", false, nil
	}
	taskFields := fields["acceptance"] != nil || fields["dependencies"] != nil || fields["parent"] != nil
	if fields["action"] == nil && (fields["title"] == nil || !taskFields && state != "todo" && state != "open") {
		return Item{}, body, false, nil
	}
	var task Item
	var action string
	for _, field := range []struct {
		name string
		dest *string
	}{{"title", &task.Title}, {"action", &action}, {"parent", &task.Parent}} {
		if n := fields[field.name]; n != nil {
			if n.Tag == "!!null" && field.name == "parent" {
				continue
			}
			if n.Kind != yaml.ScalarNode || n.Tag != "!!str" || strings.TrimSpace(n.Value) == "" {
				return Item{}, "", false, fmt.Errorf("expected text for %s", field.name)
			}
			*field.dest = strings.TrimSpace(n.Value)
		}
	}
	for _, field := range []struct {
		name string
		dest *[]string
	}{{"acceptance", &task.Acceptance}, {"dependencies", &task.Dependencies}} {
		if n := fields[field.name]; n != nil {
			values := []*yaml.Node{n}
			if n.Kind == yaml.SequenceNode {
				if len(n.Content) > maxMarkdownTasks {
					return Item{}, "", false, fmt.Errorf("too many entries for %s", field.name)
				}
				values = n.Content
			}
			for _, v := range values {
				if v.Kind != yaml.ScalarNode || v.Tag != "!!str" || strings.TrimSpace(v.Value) == "" {
					return Item{}, "", false, fmt.Errorf("expected text entries for %s", field.name)
				}
				*field.dest = append(*field.dest, strings.TrimSpace(v.Value))
			}
		}
	}
	if task.Title == "" {
		task.Title = action
	} else if action != "" && action != task.Title {
		task.Title += " — " + action
	}
	return task, "", false, nil
}

func orderMarkdown(items []Item, cards map[string][]string, done map[string]bool, prefix string) ([]Item, error) {
	byID := make(map[string]Item)
	resolve := func(ref string) (string, error) {
		name := ref
		if strings.HasPrefix(name, "[[") && strings.HasSuffix(name, "]]") {
			name, _, _ = strings.Cut(name[2:len(name)-2], "|")
			name = strings.TrimSpace(name)
		}
		if !strings.HasSuffix(name, ".md") {
			name += ".md"
		}
		if prefix != "" && strings.HasPrefix(name, prefix) {
			relative := strings.TrimPrefix(name, prefix)
			_, local := done[name]
			_, qualified := done[relative]
			if local && qualified {
				return "", fmt.Errorf("ambiguous card %q", ref)
			}
			if !local {
				name = relative
			}
		} else if matches := cards[name]; len(matches) > 1 {
			return "", fmt.Errorf("ambiguous card %q", ref)
		} else if len(matches) == 1 {
			name = matches[0]
		}
		closed, ok := done[name]
		if !ok {
			return "", fmt.Errorf("unresolved card %q", ref)
		}
		if closed {
			return "", nil
		}
		return name, nil
	}
	for _, item := range items {
		if _, exists := byID[item.ID]; exists {
			return nil, fmt.Errorf("duplicate task %q", item.ID)
		}
		if _, card := done[item.ID]; card {
			if item.Parent != "" {
				parent, err := resolve(item.Parent)
				if err != nil {
					return nil, fmt.Errorf("%q: %w", item.ID, err)
				}
				item.Parent = parent
			}
			deps := item.Dependencies
			item.Dependencies = nil
			seen := make(map[string]bool)
			for _, ref := range deps {
				id, err := resolve(ref)
				if err != nil {
					return nil, fmt.Errorf("%q: %w", item.ID, err)
				}
				if id != "" && !seen[id] {
					item.Dependencies = append(item.Dependencies, id)
					seen[id] = true
				}
			}
		}
		byID[item.ID] = item
	}
	var ordered []Item
	visited := map[string]bool{}
	var visit func(string) error
	visit = func(id string) error {
		if finished, seen := visited[id]; seen {
			if !finished {
				return fmt.Errorf("Markdown task cycle at %q", id)
			}
			return nil
		}
		visited[id] = false
		item := byID[id]
		if item.Parent != "" {
			if err := visit(item.Parent); err != nil {
				return err
			}
		}
		for _, dep := range item.Dependencies {
			if err := visit(dep); err != nil {
				return err
			}
		}
		visited[id] = true
		ordered = append(ordered, item)
		return nil
	}
	for _, item := range items {
		if err := visit(item.ID); err != nil {
			return nil, err
		}
	}
	return ordered, nil
}
