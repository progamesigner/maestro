package crew

import (
	"context"
	"strings"

	"github.com/progamesigner/maestro/internal/hc"
)

// installedBaton is where `baton install-remote` puts baton on another machine, often outside PATH there.
const installedBaton = "$HOME/.local/bin/baton"

// BatonOn returns how to run baton on machine: want when it is given, else the installed copy when that
// machine has one, else "baton" from its PATH.
func BatonOn(ctx context.Context, t hc.Terminals, machine, want string) string {
	if want != "" {
		return want
	}
	res, err := t.Exec(ctx, hc.ExecSpec{
		Argv:    []string{"sh", "-c", `b="` + installedBaton + `"; [ -x "$b" ] && printf %s "$b"`},
		On:      machine,
		Timeout: 10,
	})
	if err != nil || res.Code != 0 || res.TimedOut {
		return "baton"
	}
	if p := strings.TrimSpace(string(res.Stdout)); p != "" {
		return p
	}
	return "baton"
}
