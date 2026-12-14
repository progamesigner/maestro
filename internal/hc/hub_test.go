package hc_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/progamesigner/maestro/internal/hc"
	"github.com/progamesigner/maestro/internal/hctest"
)

func TestOnHubRoutesTerminalCalls(t *testing.T) {
	ctx := context.Background()
	core := hctest.New()
	for _, a := range []string{"t1", "vps/t1", "vps/t2", "lap/t1"} {
		core.AddTerminal(a, map[string]string{"k": "v"})
	}
	var ran []string
	core.ExecFunc = func(_ context.Context, spec hc.ExecSpec) (hc.ExecResult, error) {
		ran = append(ran, spec.On)
		return hc.ExecResult{}, nil
	}
	h := hc.OnHub(core, "vps")

	got, err := h.Get(ctx, "t1")
	if err != nil || got.Address != "t1" {
		t.Fatalf("get = %+v, %v", got, err)
	}
	list, _ := h.List(ctx, map[string]string{"k": "v"})
	var names []string
	for _, x := range list {
		names = append(names, x.Address)
	}
	if !slices.Equal(slices.Sorted(slices.Values(names)), []string{"t1", "t2"}) {
		t.Fatalf("list = %v, want the hub's t1 and t2 only", names)
	}
	if err := h.Kill(ctx, "t2"); err != nil {
		t.Fatal(err)
	}
	if x, _ := core.Get(ctx, "vps/t2"); x.State != "finished" {
		t.Fatal("kill missed the hub's t2")
	}
	run, err := h.Run(ctx, hc.RunSpec{Argv: []string{"sleep"}})
	if err != nil || strings.Contains(run.Address, "/") || core.Runs[0].Spec.On != "vps" {
		t.Fatalf("run = %+v, %v; spec %+v", run, err, core.Runs[0].Spec)
	}
	if _, err := h.Exec(ctx, hc.ExecSpec{Argv: []string{"true"}}); err != nil || ran[0] != "vps" {
		t.Fatalf("exec ran on %v, %v", ran, err)
	}

	for name, call := range map[string]func() error{
		"get":  func() error { _, err := h.Get(ctx, "lap/t1"); return err },
		"send": func() error { return h.Send(ctx, "lap/t1", "x", "") },
		"run":  func() error { _, err := h.Run(ctx, hc.RunSpec{Argv: []string{"x"}, On: "lap"}); return err },
		"exec": func() error { _, err := h.Exec(ctx, hc.ExecSpec{Argv: []string{"x"}, On: "lap"}); return err },
	} {
		if err := call(); err == nil || !strings.Contains(err.Error(), "run this on the hub") {
			t.Errorf("%s two hops away: %v", name, err)
		}
	}
}

func TestOnHubRefusesTwoHops(t *testing.T) {
	ctx := context.Background()
	core := hctest.New()
	core.AddMachine("lap")
	h := hc.OnHub(core, "vps")
	if _, err := h.Get(ctx, "lap/t1"); !errors.Is(err, hc.ErrUnreachable) {
		t.Fatalf("get: %v", err)
	}
	m, ok := h.(hc.Machines)
	if !ok {
		t.Fatal("the hub connection cannot name other machines")
	}
	if _, err := m.On("lap").DocGet(ctx, "x"); !errors.Is(err, hc.ErrUnreachable) || !strings.Contains(err.Error(), "run this on the hub") {
		t.Fatalf("doc on lap: %v", err)
	}
	if _, err := m.On("lap").Status(ctx, "t1"); !errors.Is(err, hc.ErrUnreachable) {
		t.Fatalf("status on lap: %v", err)
	}
	if err := m.On("lap").Send(ctx, "t1", "hi", "idle"); !errors.Is(err, hc.ErrUnreachable) {
		t.Fatalf("send on lap: %v", err)
	}
}
