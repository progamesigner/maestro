package cli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/progamesigner/maestro/internal/crew"
)

// The commands merged after the security round print stored fields flat too: close, lease break, log,
// doctor and remove, and peek strips controls from the screen it shows.
func TestLaterPrintPathsStayFlat(t *testing.T) {
	h := doctorEnv(t)
	id := h.crew()
	h.env["HC_TERMINAL_ID"] = "t1"
	h.ok("cue", "@engineer hi")
	h.ok("lease", "src/**")

	ctx := context.Background()
	name := "q" + forged
	h.core.AddTerminal("t5", map[string]string{crew.LabelCrew: id, crew.LabelMember: name})
	doc, _ := h.core.DocGet(ctx, "maestro-"+id)
	var c crew.Crew
	if err := json.Unmarshal(doc.Value, &c); err != nil {
		t.Fatal(err)
	}
	c.Title = forged
	c.Members[name] = &crew.Member{Name: name, Agent: "codex", Mode: crew.Shared, Terminal: "t5", On: forged}
	c.Leases[0].Member = name
	if _, err := h.core.DocSet(ctx, "maestro-"+id, c, doc.Version); err != nil {
		t.Fatal(err)
	}
	seg := "maestro-" + id + "-log-0001"
	sdoc, _ := h.core.DocGet(ctx, seg)
	from, _ := json.Marshal("pm" + forged)
	raw := strings.Replace(string(sdoc.Value), `"from":"pm"`, `"from":`+string(from), 1)
	if _, err := h.core.DocSet(ctx, seg, json.RawMessage(raw), sdoc.Version); err != nil {
		t.Fatal(err)
	}

	clean(t, "log", h.ok("log"))
	out, errs, _ := h.run("doctor")
	clean(t, "doctor", out+errs)
	out, errs, _ = h.run("lease", "break", "src/**")
	clean(t, "lease break", out+errs)
	h.core.Screens["t2"] = "ok\x1b[2J done"
	if out := h.ok("peek", "engineer"); strings.Contains(out, "\x1b") || !strings.Contains(out, "ok[2J done") {
		t.Errorf("peek kept a control or lost the screen: %q", out)
	}
	out, errs, _ = h.run("close")
	clean(t, "close", out+errs)
	out, errs, _ = h.run("remove", name, "--crew", id)
	clean(t, "remove", out+errs)
}
