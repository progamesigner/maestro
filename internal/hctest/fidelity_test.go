package hctest

import (
	"errors"
	"strings"
	"testing"

	"github.com/progamesigner/maestro/internal/hc"
)

func kindOf(err error) string {
	var e *hc.Error
	if errors.As(err, &e) {
		return e.Kind
	}
	if err != nil {
		return "other: " + err.Error()
	}
	return ""
}

// TestFakeAnswersAsTheRealCore pins the answers herdr-core 0.1.23 gave in e2e/fidelity_test.go on w-e2e2.
func TestFakeAnswersAsTheRealCore(t *testing.T) {
	ctx := t.Context()
	c := New()
	c.AddTerminal("t1", nil) // live, never reported
	c.AddMachine("b")
	c.Statuses["t2"] = "blocked"
	c.Run(ctx, hc.RunSpec{Name: "dev"})

	if s, err := c.Status(ctx, "t1"); s != "" || err != nil {
		t.Errorf("status of a live terminal that never reported = %q, %v; want \"\", nil", s, err)
	}
	c.Kill(ctx, "t1")
	if _, err := c.Status(ctx, "t1"); kindOf(err) != "finished" {
		t.Errorf("status of a finished terminal: %v, want finished", err)
	}
	for name, err := range map[string]error{
		"status t999":         second(c.Status(ctx, "t999")),
		"status b/t999":       second(c.Status(ctx, "b/t999")),
		"get b/t999":          second(c.Get(ctx, "b/t999")),
		"send b/t999":         c.Send(ctx, "b/t999", "x", "idle"),
		"get nosuch/t1":       second(c.Get(ctx, "nosuch/t1")),
		"status nosuch/t1":    second(c.Status(ctx, "nosuch/t1")),
		"send nosuch/t1":      c.Send(ctx, "nosuch/t1", "x", "idle"),
		"kill nosuch/t1":      c.Kill(ctx, "nosuch/t1"),
		"label nosuch/t1":     c.Label(ctx, "nosuch/t1", map[string]string{"k": "v"}),
		"read nosuch/t1":      second(c.Read(ctx, "nosuch/t1", 5)),
		"doc.get on nosuch":   second(c.On("nosuch").DocGet(ctx, "d")),
		"send to blocked":     c.Send(ctx, "t2", "x", ""),
		"run with taken name": second(c.Run(ctx, hc.RunSpec{Name: "dev"})),
		"doc name 33 chars":   second(c.DocSet(ctx, strings.Repeat("a", 33), 1, 0)),
		"doc name upper case": second(c.DocSet(ctx, "Maestro", 1, 0)),
		"doc get 33 chars":    second(c.DocGet(ctx, strings.Repeat("a", 33))),
		"doc over 1 MiB":      second(c.DocSet(ctx, "big", strings.Repeat("x", 1<<20), 0)),
	} {
		want := map[string]string{
			"status t999": "not_found", "status b/t999": "not_found", "get b/t999": "not_found", "send b/t999": "not_found",
			"send to blocked": "blocked", "run with taken name": "name_taken",
			"doc name 33 chars": "invalid_params", "doc name upper case": "invalid_params",
			"doc get 33 chars": "invalid_params", "doc over 1 MiB": "invalid_params",
		}[name]
		if want == "" {
			want = "machine_unknown"
		}
		if got := kindOf(err); got != want {
			t.Errorf("%s: kind %q (%v), want %q", name, got, err, want)
		}
	}
	if _, err := c.DocSet(ctx, strings.Repeat("a", 30)+"-.", 1, 0); err != nil {
		t.Errorf("a 32-character doc name: %v", err)
	}
}

func second[T any](_ T, err error) error { return err }

// TestLocalExecTimeout: as on the real core, a command past its timeout ends with TimedOut and no exit code.
func TestLocalExecTimeout(t *testing.T) {
	res, err := LocalExec(t.Context(), hc.ExecSpec{Argv: []string{"sleep", "5"}, Timeout: 0.1})
	if err != nil || !res.TimedOut || res.Code != -1 {
		t.Fatalf("exec past its timeout = %+v, %v", res, err)
	}
	if res, err := LocalExec(t.Context(), hc.ExecSpec{Argv: []string{"true"}, Timeout: 5}); err != nil || res.TimedOut || res.Code != 0 {
		t.Fatalf("exec within its timeout = %+v, %v", res, err)
	}
	if _, err := LocalExec(t.Context(), hc.ExecSpec{Argv: []string{"true"}, Timeout: 601}); kindOf(err) != "invalid_params" {
		t.Fatalf("exec with a 601 s timeout: %v", err)
	}
}
