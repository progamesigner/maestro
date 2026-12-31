package tasksource

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
)

type BrowsePage struct {
	Folders    []string `json:"folders"`
	Notes      []string `json:"notes"`
	NextCursor string   `json:"next_cursor,omitempty"`
}

// TestConnection checks list access even when the vault is empty.
func TestConnection(ctx context.Context, profile string, getenv func(string) string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	c, err := newMuninnClient(ctx, profile, getenv)
	if err != nil {
		return err
	}
	defer c.http.CloseIdleConnections()
	_, _, err = c.children(ctx, "", "files", "", 1)
	return err
}

// Muninn uses standard base64 cursors, so a dot separates the two views unambiguously.
var viewCursor = regexp.MustCompile(`^[a-zA-Z0-9+/]{1,128}={0,2}$`)

// Browse lists one page per unfinished view. A page may contain only deeper descendants.
func Browse(ctx context.Context, profile, folder, cursor string, getenv func(string) string) (BrowsePage, error) {
	if folder != "" && !muninnPath(folder) {
		return BrowsePage{}, errors.New("select a relative Muninn folder path")
	}
	dirs, files, ok := strings.Cut(cursor, ".")
	if cursor != "" && (!ok || cursor == "." ||
		dirs != "" && !viewCursor.MatchString(dirs) ||
		files != "" && !viewCursor.MatchString(files)) {
		return BrowsePage{}, errors.New("invalid Muninn cursor, reopen the folder")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	c, err := newMuninnClient(ctx, profile, getenv)
	if err != nil {
		return BrowsePage{}, err
	}
	defer c.http.CloseIdleConnections()
	page := BrowsePage{Folders: []string{}, Notes: []string{}}
	if cursor == "" || dirs != "" {
		page.Folders, dirs, err = c.children(ctx, folder, "dirs", dirs, muninnNotes)
		if err != nil {
			return BrowsePage{}, err
		}
	}
	if cursor == "" || files != "" {
		page.Notes, files, err = c.children(ctx, folder, "files", files, muninnNotes)
		if err != nil {
			return BrowsePage{}, err
		}
	}
	if dirs != "" || files != "" {
		page.NextCursor = dirs + "." + files
	}
	return page, nil
}

func (c *muninnClient) children(ctx context.Context, folder, view, cursor string, limit int) ([]string, string, error) {
	args := map[string]any{"view": view, "limit": limit}
	prefix := ""
	if folder != "" {
		args["path_prefix"] = folder
		prefix = folder + "/"
	}
	if cursor != "" {
		args["cursor"] = cursor
	}
	var page muninnListPage
	if err := c.call(ctx, "list_memory_notes", args, &page); err != nil {
		return nil, "", err
	}
	invalid := errors.New("Muninn returned an invalid or stale listing")
	if page.Stale || page.Items == nil || len(page.Items) > limit {
		return nil, "", invalid
	}
	next := ""
	if page.Next != nil {
		next = *page.Next
		if len(page.Items) == 0 || next == cursor || !viewCursor.MatchString(next) {
			return nil, "", invalid
		}
	}
	children := []string{}
	for _, name := range page.Items {
		if !validVaultPath(name) {
			return nil, "", invalid
		}
		// Muninn derives directories after prefix filtering, including the folder and its parents.
		if view == "dirs" && strings.HasPrefix(prefix, name+"/") {
			continue
		}
		child, ok := strings.CutPrefix(name, prefix)
		if !ok {
			return nil, "", invalid
		}
		if strings.Contains(name, "%") || view == "files" && !strings.HasSuffix(name, ".md") {
			continue
		}
		if !strings.Contains(child, "/") {
			children = append(children, name)
		}
	}
	return children, next, nil
}
