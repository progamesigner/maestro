//go:build unix

package cli

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeHC writes a stand-in for hc whose connect answers every call with version 7.
func fakeHC(t *testing.T) string {
	bin := filepath.Join(t.TempDir(), "hc")
	script := `#!/bin/sh
while read -r line; do
  id=$(printf '%s' "$line" | sed 's/.*"id":\([0-9]*\).*/\1/')
  printf '{"jsonrpc":"2.0","id":%s,"result":{"version":7}}\n' "$id"
done
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func dialWith(bin string) Env {
	return System(func(k string) string {
		if k == "BATON_HC" {
			return bin
		}
		return ""
	}, nil, nil, "baton")
}

// TestDialOutlivesCancel: after Ctrl-C, baton still writes through its hc connect to release a claim.
func TestDialOutlivesCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	core, closeCore, err := dialWith(fakeHC(t)).Dial(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	defer closeCore()
	cancel()
	if v, err := core.DocSet(context.WithoutCancel(ctx), "maestro-x-cur", map[string]int{}, 6); err != nil || v != 7 {
		t.Fatalf("doc.set after cancel = %d, %v", v, err)
	}
}

// TestDialOutlivesCtrlC: a terminal's Ctrl-C sends SIGINT to baton's whole process group. This test runs
// itself as that baton, in a group of its own, and interrupts the group after it has dialled.
func TestDialOutlivesCtrlC(t *testing.T) {
	if os.Getenv("BATON_DIAL_CHILD") != "" {
		dialChild()
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestDialOutlivesCtrlC$")
	cmd.Env = append(os.Environ(), "BATON_DIAL_CHILD="+fakeHC(t))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	lines := bufio.NewScanner(out)
	if !lines.Scan() || lines.Text() != "dialled" {
		t.Fatalf("child: %q", lines.Text())
	}
	syscall.Kill(-cmd.Process.Pid, syscall.SIGINT)
	var got []string
	for lines.Scan() {
		got = append(got, lines.Text())
	}
	cmd.Wait()
	if len(got) == 0 || got[0] != "doc.set 7 <nil>" {
		t.Fatalf("after Ctrl-C the child printed %q, want a doc.set that worked", got)
	}
}

// dialChild acts as baton: it dials, waits for Ctrl-C as main does, then writes once more.
func dialChild() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	core, closeCore, err := dialWith(os.Getenv("BATON_DIAL_CHILD")).Dial(ctx, "")
	if err != nil {
		fmt.Println("dial:", err)
		return
	}
	defer closeCore()
	fmt.Println("dialled")
	select {
	case <-ctx.Done():
	case <-time.After(10 * time.Second):
	}
	time.Sleep(100 * time.Millisecond) // let a hc connect hit by the SIGINT exit
	v, err := core.DocSet(context.WithoutCancel(ctx), "maestro-x-cur", map[string]int{}, 6)
	fmt.Println(strings.TrimSpace(fmt.Sprintf("doc.set %d %v", v, err)))
}
