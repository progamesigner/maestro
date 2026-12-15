package cli

import (
	"regexp"
	"strings"
	"testing"

	"github.com/progamesigner/maestro/internal/ensemble"
)

func TestLimitIsThePersonsCall(t *testing.T) {
	h := newHarness(t)
	h.ensemble() // pm and engineer
	if out := h.ok("limit"); !strings.Contains(out, "has 2 of 4 players") {
		t.Fatalf("limit said %q", out)
	}
	h.env["HC_TERMINAL_ID"] = "t1" // pm's terminal
	h.fails("only you can change the player limit", "limit", "6")
	h.env["HC_TERMINAL_ID"] = ""
	h.fails("a player limit must be 1 to 32", "limit", "33")
	if out := h.ok("limit", "6"); !strings.Contains(out, "may hold 6 players") {
		t.Fatalf("limit 6 said %q", out)
	}
	if out := h.ok("limit"); !strings.Contains(out, "has 2 of 6 players") {
		t.Fatalf("limit said %q", out)
	}
}

// roomFor lets the ensemble hold n players, set as the person.
func (h *harness) roomFor(n string) {
	term := h.env["HC_TERMINAL_ID"]
	h.env["HC_TERMINAL_ID"] = ""
	h.ok("limit", n)
	h.env["HC_TERMINAL_ID"] = term
}

func TestAFullEnsembleStartsNothing(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	h.ensemble()
	h.roomFor("2")
	h.fails("The ensemble has 2 of 2 players. Ask @you to run: baton limit 3", "add", "dev", "--agent", "codex", "--spawn")
	if len(h.core.Runs) != 0 {
		t.Fatalf("a refused add started %d terminals", len(h.core.Runs))
	}
}

func TestAFailedStartFreesItsSeat(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	h.ensemble()
	h.roomFor("3")
	h.fails("is not in a git repository", "add", "dev", "--agent", "codex", "--spawn", "--mode", "worktree")
	h.ok("add", "dev", "--agent", "codex", "--spawn")
}

func TestASpawnedAgentGetsTheNewNames(t *testing.T) {
	h := newHarness(t)
	h.getwd = h.dir
	id := h.ensemble()
	h.ok("add", "dev", "--agent", "codex", "--spawn")
	env := h.core.Runs[len(h.core.Runs)-1].Spec.Env
	if env["MAESTRO_ENSEMBLE"] != id || env["MAESTRO_PLAYER"] != "dev" || len(env) != 2 {
		t.Fatalf("env = %v", env)
	}
}

func TestAStartingPlayerCannotBeRevived(t *testing.T) {
	h := newHarness(t)
	id := h.ensemble()
	if _, err := (&ensemble.Store{Core: h.core}).Reserve(t.Context(), id, ensemble.Player{Name: "dev", Agent: "codex"}); err != nil {
		t.Fatal(err)
	}
	h.env["HC_TERMINAL_ID"] = ""
	h.fails("dev is still starting; wait for its start to end, or remove it once it is interrupted", "revive", "dev")
}

func TestStatusShowsAStartingPlayer(t *testing.T) {
	h := newHarness(t)
	id := h.ensemble()
	if _, err := (&ensemble.Store{Core: h.core}).Reserve(t.Context(), id, ensemble.Player{Name: "dev", Agent: "codex"}); err != nil {
		t.Fatal(err)
	}
	if out := h.ok("status"); !regexp.MustCompile(`(?m)^  dev +codex .* - +starting `).MatchString(out) {
		t.Fatalf("status:\n%s", out)
	}
}
