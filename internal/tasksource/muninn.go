package tasksource

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const (
	muninnNotes = 256
	muninnBytes = 16 << 20
)

var muninnProfileName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,31}$`)

type muninnProfile struct {
	URL     string
	Agent   string
	User    string
	Headers map[string]string
}

func (p muninnProfile) valid() bool {
	u, err := url.Parse(p.URL)
	if strings.TrimSpace(p.Agent) == "" || strings.TrimSpace(p.User) == "" {
		return false
	}
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(p.URL, "#") {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback())
}

func muninnPath(s string) bool {
	return validVaultPath(s) && !strings.Contains(s, "%")
}

func validVaultPath(s string) bool {
	return s != "." && fs.ValidPath(s) && !strings.Contains(s, "\\") && strings.IndexFunc(s, unicode.IsControl) < 0
}

// ReadMuninn reads one .md note or all notes below a canonical vault folder.
func ReadMuninn(ctx context.Context, cfg Config, getenv func(string) string) ([]Item, error) {
	root := strings.TrimSuffix(cfg.Path, "/")
	if !muninnPath(root) {
		return nil, errors.New("select a relative Muninn note or folder path")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	c, err := newMuninnClient(ctx, cfg.Profile, getenv)
	if err != nil {
		return nil, err
	}
	defer c.http.CloseIdleConnections()

	prefix, _ := path.Split(root)
	names := []string{root}
	if !strings.HasSuffix(cfg.Path, ".md") {
		prefix = root + "/"
		names, err = c.list(ctx, root)
		if err != nil {
			return nil, err
		}
	}
	docs := make(map[string]string, len(names))
	for _, name := range names {
		var note struct {
			Content *string
			Stale   bool
		}
		if err := c.call(ctx, "read_memory_note", map[string]any{"path": name, "backlinks": false}, &note); err != nil {
			return nil, err
		}
		if note.Content == nil || note.Stale {
			return nil, errors.New("Muninn returned a missing or stale note")
		}
		docs[strings.TrimPrefix(name, prefix)] = *note.Content
	}
	items, err := parseMarkdown(docs, prefix)
	if err != nil {
		return nil, errors.New("check the tasks and links in the selected Muninn notes")
	}
	return items, nil
}

type muninnClient struct {
	profile   muninnProfile
	http      http.Client
	remaining int
}

func newMuninnClient(ctx context.Context, profile string, getenv func(string) string) (*muninnClient, error) {
	p, err := resolveProfile(ctx, profile, getenv)
	if err != nil {
		return nil, err
	}
	c := &muninnClient{profile: p, remaining: muninnBytes}
	c.http.Transport = &http.Transport{
		MaxResponseHeaderBytes: 64 << 10,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			// Plain HTTP must stay on loopback even if localhost resolves elsewhere.
			if host, port, err := net.SplitHostPort(address); err == nil && host == "localhost" {
				address = net.JoinHostPort("127.0.0.1", port)
			}
			return (&net.Dialer{}).DialContext(ctx, network, address)
		},
	}
	c.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c, nil
}

type muninnListPage struct {
	Items []string
	Next  *string `json:"next_cursor"`
	Stale bool
}

func (c *muninnClient) list(ctx context.Context, root string) ([]string, error) {
	args := map[string]any{"path_prefix": root, "limit": muninnNotes}
	var names []string
	seen := map[string]bool{}
	for {
		var page muninnListPage
		if err := c.call(ctx, "list_memory_notes", args, &page); err != nil {
			return nil, err
		}
		if page.Stale || len(page.Items) == 0 || len(page.Items) > muninnNotes-len(names) {
			return nil, errors.New("select a current Muninn folder with 1 to 256 notes")
		}
		for _, name := range page.Items {
			if !strings.HasPrefix(name, root+"/") || !muninnPath(name) || !strings.HasSuffix(name, ".md") || seen[name] {
				return nil, errors.New("check the full Muninn folder path for invalid or duplicate notes")
			}
			seen[name] = true
			names = append(names, name)
		}
		if page.Next == nil {
			return names, nil
		}
		if *page.Next == "" || len(names) == muninnNotes {
			return nil, errors.New("Muninn list incomplete; select a smaller folder")
		}
		args["cursor"] = *page.Next
	}
}

// Keep transport, JSON and server errors private because they can contain credentials or notes.
func (c *muninnClient) call(ctx context.Context, tool string, args map[string]any, out any) error {
	args["agent"], args["user"] = c.profile.Agent, c.profile.User
	body, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": tool, "arguments": args},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.profile.URL, bytes.NewReader(body))
	if err != nil {
		return errors.New("invalid Muninn endpoint")
	}
	for k, v := range c.profile.Headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("Muninn request failed; check the profile and connection")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New("Muninn request refused; check the profile")
	}
	r := &io.LimitedReader{R: resp.Body, N: int64(c.remaining) + 1}
	var data []byte
	if strings.EqualFold(strings.TrimSpace(strings.SplitN(resp.Header.Get("Content-Type"), ";", 2)[0]), "text/event-stream") {
		stream := bufio.NewReader(r)
		for {
			data, err = stream.ReadBytes('\n')
			if bytes.HasPrefix(data, []byte("data:")) {
				data = data[5:]
				break
			}
			if err != nil {
				break
			}
		}
	} else {
		data, err = io.ReadAll(r)
	}
	c.remaining = int(r.N) - 1
	if c.remaining < 0 {
		return errors.New("Muninn responses too large; select fewer notes")
	}
	var reply struct {
		ID     int
		Error  json.RawMessage
		Result struct {
			IsError           bool
			StructuredContent json.RawMessage
		}
	}
	if err != nil && err != io.EOF || json.Unmarshal(data, &reply) != nil || reply.ID != 1 ||
		reply.Error != nil || reply.Result.IsError || json.Unmarshal(reply.Result.StructuredContent, out) != nil {
		return errors.New("Muninn returned an invalid or unsuccessful tool response")
	}
	return nil
}
