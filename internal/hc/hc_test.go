package hc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
)

// With BATON_FAKE_HC set, the test binary acts as `hc connect` for the tests below.
func TestMain(m *testing.M) {
	if os.Getenv("BATON_FAKE_HC") == "1" {
		fakeConnect()
		return
	}
	os.Exit(m.Run())
}

func fakeConnect() {
	docs := map[string]json.RawMessage{}
	versions := map[string]uint64{}
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 1<<20), 4<<20)
	out := json.NewEncoder(os.Stdout)
	for in.Scan() {
		var req struct {
			ID     uint64         `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if err := json.Unmarshal(in.Bytes(), &req); err != nil {
			os.Exit(2)
		}
		// A notification first, which the client must skip.
		out.Encode(map[string]any{"jsonrpc": "2.0", "method": "heartbeat"})
		name, _ := req.Params["name"].(string)
		if on, ok := req.Params["on"].(string); ok {
			name = on + ":" + name
		}
		switch req.Method {
		case "doc.get":
			v := docs[name]
			if v == nil {
				v = json.RawMessage("null")
			}
			out.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"value": v, "version": versions[name]}})
		case "doc.set":
			if uint64(req.Params["version"].(float64)) != versions[name] {
				out.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{
					"code": -32000, "message": fmt.Sprintf("document %q moved", name),
					"data": map[string]any{"kind": "conflict", "hint": "read doc.get and retry with its version"}}})
				continue
			}
			b, _ := json.Marshal(req.Params["value"])
			docs[name] = b
			versions[name]++
			out.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"version": versions[name]}})
		case "terminal.get":
			res := map[string]any{"state": "live", "status": map[string]any{"state": "idle"}}
			if req.Params["terminal"] == "t9" {
				res = map[string]any{"state": "finished", "status": nil}
			}
			out.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": res})
		default:
			out.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32601, "message": "no such method"}})
		}
	}
}

func dialFake(t *testing.T, on string) *Client {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("BATON_FAKE_HC", "1")
	// The fake ignores its "connect" argument.
	c, err := Dial(context.Background(), exe, on)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestDocRoundTripAndConflict(t *testing.T) {
	ctx := context.Background()
	c := dialFake(t, "")
	d, err := c.DocGet(ctx, "maestro-x")
	if err != nil || d.Exists() || d.Version != 0 {
		t.Fatalf("fresh doc = %+v, %v", d, err)
	}
	v, err := c.DocSet(ctx, "maestro-x", map[string]int{"a": 1}, 0)
	if err != nil || v != 1 {
		t.Fatalf("set = %d, %v", v, err)
	}
	if _, err := c.DocSet(ctx, "maestro-x", map[string]int{"a": 2}, 0); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale set err = %v, want ErrConflict", err)
	}
	d, err = c.DocGet(ctx, "maestro-x")
	if err != nil || !d.Exists() || string(d.Value) != `{"a":1}` {
		t.Fatalf("doc = %s v%d, %v", d.Value, d.Version, err)
	}
}

func TestOnSelectsMachine(t *testing.T) {
	ctx := context.Background()
	c := dialFake(t, "vps")
	if _, err := c.DocSet(ctx, "maestro-x", 1, 0); err != nil {
		t.Fatal(err)
	}
	local := dialFake(t, "")
	if d, _ := local.DocGet(ctx, "maestro-x"); d.Exists() {
		t.Fatal("a write with on=vps landed on the local core")
	}
}

func TestStatusAndUnknownMethod(t *testing.T) {
	c := dialFake(t, "")
	s, err := c.Status(context.Background(), "t1")
	if err != nil || s != "idle" {
		t.Fatalf("status = %q, %v", s, err)
	}
	if _, err := c.Status(context.Background(), "t9"); err == nil {
		t.Fatal("a finished terminal reported a status")
	}
	var e *Error
	if err := c.Call("nope", map[string]any{}, nil); !errors.As(err, &e) || e.Code != -32601 {
		t.Fatalf("err = %v", err)
	}
}
