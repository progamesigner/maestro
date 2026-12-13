package crew

import (
	"context"
	"fmt"
	"strings"

	"github.com/progamesigner/maestro/internal/hc"
)

// installedBaton is where baton is installed by hand on another machine, often outside PATH there.
const installedBaton = "$HOME/.local/bin/baton"

// BatonOn returns how to run baton on machine: want when it is given, else the installed copy when that
// machine has one, else "baton" from its PATH. It fails when it cannot ask the machine.
func BatonOn(ctx context.Context, t hc.Terminals, machine, want string) (string, error) {
	if want != "" {
		return want, nil
	}
	res, err := t.Exec(ctx, hc.ExecSpec{
		Argv:    []string{"sh", "-c", `b="` + installedBaton + `"; [ -x "$b" ] && printf %s "$b"`},
		On:      machine,
		Timeout: 10,
	})
	switch {
	case err != nil:
		return "", fmt.Errorf("look for baton on %s: %w", machine, err)
	case res.TimedOut:
		return "", fmt.Errorf("look for baton on %s: no answer in 10s", machine)
	}
	if p := strings.TrimSpace(string(res.Stdout)); res.Code == 0 && p != "" {
		return p, nil
	}
	return "baton", nil
}

// BatonNote tells an agent on another machine how to run baton there; it is empty for plain "baton".
func BatonNote(path string) string {
	if path == "" || path == "baton" {
		return ""
	}
	return fmt.Sprintf("On this machine baton is %s: run that wherever these notes say baton.\n", path)
}
