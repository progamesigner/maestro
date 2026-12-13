//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
)

// TestRemoteTerminalThroughTheHub checks what the fake assumes for remote members (hctest's On): the hub
// answers terminal.get and terminal.send --if for machine/tN, and a label watch on the hub hears that
// terminal's status events.
func TestRemoteTerminalThroughTheHub(t *testing.T) {
	hub, lap := Start(t), Start(t)
	dev := lap.Agent("dev", "idle")
	var via []string
	for _, kv := range lap.Env {
		k, _, _ := strings.Cut(kv, "=")
		if k == "HOME" || strings.HasPrefix(k, "XDG_") || k == "HC_SESSION" {
			via = append(via, kv)
		}
	}
	hub.Hc("machine", "add", "--via", "env "+strings.Join(via, " ")+" sh -c", "--name", "lap", "--session", lap.Session)
	t.Cleanup(func() { hub.Run("", "", "hc", "machine", "rm", "lap") }) // before lap's leak check
	addr := "lap/" + dev.Addr
	var got hc.Terminal
	var err error
	if !poll(func() bool {
		var raw json.RawMessage
		if raw, err = hub.API("terminal.get", map[string]any{"terminal": addr}); err == nil {
			err = json.Unmarshal(raw, &got)
		}
		return err == nil && got.Status != nil
	}) {
		t.Fatalf("terminal.get %s on the hub: %+v, %v", addr, got, err)
	}
	if got.Status.State != "idle" {
		t.Fatalf("%s is %q on the hub, want idle", addr, got.Status.State)
	}
	if _, err := hub.API("terminal.label", map[string]any{"terminal": addr, "labels": map[string]string{"maestro.crew": "e2e"}}); err != nil {
		t.Fatalf("label %s from the hub: %v", addr, err)
	}

	// The courier's own subscriber, pointed at the hub.
	for _, kv := range hub.Env {
		if k, v, _ := strings.Cut(kv, "="); k == "HOME" || strings.HasPrefix(k, "XDG_") || k == "HC_SESSION" {
			t.Setenv(k, v)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	lines, err := hc.Subscriber{}.Subscribe(ctx, hc.Watch{Labels: map[string]string{"maestro.crew": "e2e"}})
	if err != nil {
		t.Fatal(err)
	}
	waitEvent := func(what string, ok func(hc.Event) bool) {
		t.Helper()
		timeout := time.After(deadline)
		for {
			select {
			case e, open := <-lines:
				if !open {
					t.Fatalf("hc events ended before %s", what)
				}
				if ok(e) {
					return
				}
			case <-timeout:
				t.Fatalf("the hub's label watch never saw %s", what)
			}
		}
	}
	waitEvent("subscribed", func(e hc.Event) bool { return e.Type == "subscribed" })

	if _, err := hub.API("terminal.send", map[string]any{"terminal": addr, "text": "from the hub", "if": "idle"}); err != nil {
		t.Fatalf("send --if idle %s from the hub: %v", addr, err)
	}
	lap.WaitScreen(dev.Addr, "from the hub")

	dev.Set("working")
	waitEvent("a status event for "+addr, func(e hc.Event) bool { return e.Type == "status" && e.Terminal == addr })
	var he *hc.Error
	if _, err := hub.API("terminal.send", map[string]any{"terminal": addr, "text": "x", "if": "idle"}); !errors.As(err, &he) || he.Kind != "status_mismatch" {
		t.Errorf("send --if idle to working %s from the hub: %v, want status_mismatch", addr, err)
	}
}
