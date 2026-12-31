package ensemble

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/progamesigner/maestro/internal/tasksource"
)

// ApplySource saves the source and its new tasks together. Disconnecting keeps all tasks.
func (s *Store) ApplySource(ctx context.Context, id, by string, config *tasksource.Config, items []tasksource.Item) (int, error) {
	now := s.now()
	var added int
	_, err := s.change(ctx, id, func(c *Ensemble) error {
		if by != You && (by == "" || by != c.Conductor) {
			return errors.New("only the conductor or you can change the task source")
		}
		old := c.TaskSource
		var err error
		added, err = c.applySource(config, items, now)
		if err == nil && added == 0 && sameSource(old, config) {
			return errStop
		}
		return err
	})
	if err != nil && !errors.Is(err, errStop) {
		return 0, err
	}
	return added, nil
}

func sameSource(a, b *tasksource.Config) bool {
	return a == b || a != nil && b != nil && *a == *b
}

// PreviewSource checks a topologically ordered plan without changing the ensemble.
func (c *Ensemble) PreviewSource(config *tasksource.Config, items []tasksource.Item) (int, error) {
	preview := *c
	preview.Tasks = slices.Clone(c.Tasks)
	return preview.applySource(config, items, time.Now().UTC())
}

// applySource works on a private document that the caller discards on error.
func (c *Ensemble) applySource(config *tasksource.Config, items []tasksource.Item, now time.Time) (int, error) {
	if config == nil {
		if len(items) > 0 {
			return 0, errors.New("tasks need a source")
		}
		c.TaskSource = nil
		return 0, nil
	}
	if strings.TrimSpace(config.Kind) == "" || strings.TrimSpace(config.Path) == "" ||
		!utf8.ValidString(config.Kind) || !utf8.ValidString(config.Path) || !utf8.ValidString(config.Profile) {
		return 0, errors.New("a task source needs a kind and path and valid UTF-8")
	}
	changed := !sameSource(c.TaskSource, config)
	cfg := *config
	c.TaskSource = &cfg
	ids := make(map[string]int, len(items))
	added := 0
	for _, item := range items {
		if strings.TrimSpace(item.ID) == "" || !utf8.ValidString(item.ID) || ids[item.ID] != 0 {
			return 0, fmt.Errorf("invalid or duplicate source task ID %q", item.ID)
		}
		identity, _ := json.Marshal([]string{cfg.Kind, cfg.Path, cfg.Profile, item.ID})
		opts := TaskOptions{Key: fmt.Sprintf("source:%x", sha256.Sum256(identity)), Acceptance: item.Acceptance}
		if item.Parent != "" {
			opts.Parent = ids[item.Parent]
			if opts.Parent == 0 {
				return 0, fmt.Errorf("source task %q needs parent %q first", item.ID, item.Parent)
			}
		}
		for _, dep := range item.Dependencies {
			if ids[dep] == 0 {
				return 0, fmt.Errorf("source task %q needs prerequisite %q first", item.ID, dep)
			}
			opts.Dependencies = append(opts.Dependencies, ids[dep])
		}
		plan, err := newTask(item.Title, "", opts, now)
		if err != nil {
			return 0, fmt.Errorf("source task %q: %w", item.ID, err)
		}
		task, err := c.addTask(plan)
		if err == nil {
			added++
		} else if !errors.Is(err, errStop) {
			return 0, fmt.Errorf("source task %q: %w", item.ID, err)
		}
		ids[item.ID] = task.ID
	}
	if added > 0 || changed {
		if err := c.checkTaskBudget(0); err != nil {
			return 0, err
		}
	}
	return added, nil
}
