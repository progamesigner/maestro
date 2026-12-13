package cli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestDialOutlivesCancel: after Ctrl-C, baton still writes through its hc connect to release a claim.
func TestDialOutlivesCancel(t *testing.T) {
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
	env := System(func(k string) string {
		if k == "BATON_HC" {
			return bin
		}
		return ""
	}, nil, nil, "baton")
	ctx, cancel := context.WithCancel(context.Background())
	core, closeCore, err := env.Dial(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	defer closeCore()
	cancel()
	if v, err := core.DocSet(context.WithoutCancel(ctx), "maestro-x-cur", map[string]int{}, 6); err != nil || v != 7 {
		t.Fatalf("doc.set after cancel = %d, %v", v, err)
	}
}
