// Package hc talks to herdr-core through `hc connect`, which speaks JSON-RPC 2.0, one message per line.
package hc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
)

// ErrConflict reports that a document changed since it was read.
var ErrConflict = errors.New("document version conflict")

// Doc is a shared document as herdr-core stores it. Version is zero for a name never written.
type Doc struct {
	Value   json.RawMessage
	Version uint64
}

// Exists reports whether the document holds a value.
func (d Doc) Exists() bool {
	v := bytes.TrimSpace(d.Value)
	return d.Version > 0 && len(v) > 0 && !bytes.Equal(v, []byte("null"))
}

// Core is the part of herdr-core that Maestro uses.
type Core interface {
	DocGet(ctx context.Context, name string) (Doc, error)
	DocSet(ctx context.Context, name string, value any, version uint64) (uint64, error)
	// Status returns the agent status word of a terminal (idle, working, done, blocked, error), or "" when it reports none.
	// It fails for a terminal that has finished.
	Status(ctx context.Context, terminal string) (string, error)
	// Send types text into a terminal only if its status is exactly ifStatus.
	Send(ctx context.Context, terminal, text, ifStatus string) error
}

// Error is an error answer from herdr-core.
type Error struct {
	Code    int
	Message string
	Kind    string
	Hint    string
}

func (e *Error) Error() string {
	if e.Hint != "" {
		return fmt.Sprintf("hc: %s (%s)", e.Message, e.Hint)
	}
	return "hc: " + e.Message
}

// Is makes errors.Is(err, ErrConflict) true for conflict answers.
func (e *Error) Is(target error) bool { return target == ErrConflict && e.Kind == "conflict" }

// Client is one `hc connect` session. Its methods are safe for concurrent use.
type Client struct {
	on     string
	cmd    *exec.Cmd
	w      io.WriteCloser
	r      *bufio.Reader
	stderr *bytes.Buffer
	mu     sync.Mutex
	id     uint64
}

// Dial starts `bin connect`. A non-empty on sends document calls to that machine (see `hc machine ls`).
func Dial(ctx context.Context, bin, on string) (*Client, error) {
	if bin == "" {
		bin = "hc"
	}
	cmd := exec.CommandContext(ctx, bin, "connect")
	ownGroup(cmd)
	stderr := &bytes.Buffer{}
	cmd.Stderr = stderr
	w, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	r, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s connect: %w", bin, err)
	}
	return &Client{on: on, cmd: cmd, w: w, r: bufio.NewReader(r), stderr: stderr}, nil
}

// Close ends the session.
func (c *Client) Close() error {
	c.w.Close()
	return c.cmd.Wait()
}

type rpcResponse struct {
	ID     *uint64         `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Kind string `json:"kind"`
			Hint string `json:"hint"`
		} `json:"data"`
	} `json:"error"`
}

// Call sends one request and decodes its result into out, which may be nil.
func (c *Client) Call(method string, params, out any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.id++
	id := c.id
	req, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		return err
	}
	if _, err := c.w.Write(append(req, '\n')); err != nil {
		return c.ended(err)
	}
	for {
		line, err := c.r.ReadBytes('\n')
		if err != nil {
			return c.ended(err)
		}
		var resp rpcResponse
		if err := json.Unmarshal(line, &resp); err != nil {
			return fmt.Errorf("hc: unreadable answer: %w", err)
		}
		if resp.ID == nil || *resp.ID != id {
			continue // a notification, or an answer to an abandoned call
		}
		if resp.Error != nil {
			return &Error{Code: resp.Error.Code, Message: resp.Error.Message, Kind: resp.Error.Data.Kind, Hint: resp.Error.Data.Hint}
		}
		if out == nil {
			return nil
		}
		return json.Unmarshal(resp.Result, out)
	}
}

func (c *Client) ended(err error) error {
	if msg := strings.TrimSpace(c.stderr.String()); msg != "" {
		return fmt.Errorf("hc connect ended: %s", msg)
	}
	return fmt.Errorf("hc connect ended: %w", err)
}

func withOn(on string, p map[string]any) map[string]any {
	if on != "" {
		p["on"] = on
	}
	return p
}

func (c *Client) DocGet(_ context.Context, name string) (Doc, error) { return c.docGet(c.on, name) }

func (c *Client) DocSet(_ context.Context, name string, value any, version uint64) (uint64, error) {
	return c.docSet(c.on, name, value, version)
}

func (c *Client) docGet(on, name string) (Doc, error) {
	var res struct {
		Value   json.RawMessage `json:"value"`
		Version uint64          `json:"version"`
	}
	if err := c.Call("doc.get", withOn(on, map[string]any{"name": name}), &res); err != nil {
		return Doc{}, err
	}
	return Doc{Value: res.Value, Version: res.Version}, nil
}

func (c *Client) docSet(on, name string, value any, version uint64) (uint64, error) {
	var res struct {
		Version uint64 `json:"version"`
	}
	err := c.Call("doc.set", withOn(on, map[string]any{"name": name, "value": value, "version": version}), &res)
	return res.Version, err
}

func (c *Client) Status(_ context.Context, terminal string) (string, error) {
	var res struct {
		State  string `json:"state"`
		Status *struct {
			State string `json:"state"`
		} `json:"status"`
	}
	if err := c.Call("terminal.get", map[string]any{"terminal": terminal}, &res); err != nil {
		return "", err
	}
	if res.State == "finished" {
		return "", &Error{Message: "terminal " + terminal + " has finished", Kind: "finished"}
	}
	if res.Status == nil {
		return "", nil
	}
	return res.Status.State, nil
}

func (c *Client) Send(_ context.Context, terminal, text, ifStatus string) error {
	p := map[string]any{"terminal": terminal, "text": text}
	if ifStatus != "" {
		p["if"] = ifStatus
	}
	return c.Call("terminal.send", p, nil)
}
