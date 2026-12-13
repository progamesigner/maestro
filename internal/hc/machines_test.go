package hc

import (
	"context"
	"testing"
)

func TestOnViewSharesTheSession(t *testing.T) {
	ctx := context.Background()
	c := dialFake(t, "")
	var _ Machines = c
	vps := c.On("vps")
	if _, err := vps.DocSet(ctx, "maestro-x", 1, 0); err != nil {
		t.Fatal(err)
	}
	if d, _ := c.DocGet(ctx, "maestro-x"); d.Exists() {
		t.Fatal("a write through On(vps) landed on the local core")
	}
	if d, err := vps.DocGet(ctx, "maestro-x"); err != nil || string(d.Value) != "1" || d.Version != 1 {
		t.Fatalf("vps doc = %s v%d, %v", d.Value, d.Version, err)
	}
	if s, err := vps.Status(ctx, "vps/t7"); err != nil || s != "idle" {
		t.Fatalf("status = %q, %v", s, err)
	}
}
