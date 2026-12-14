package hctest

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"time"

	"github.com/progamesigner/maestro/internal/hc"
)

// LocalExec is an ExecFunc that runs the command on this machine, whatever On says.
// Git sees no user or system configuration, so tests do not depend on the machine.
// A Timeout (seconds, at most 600, as on the real core) ends the command and sets TimedOut.
func LocalExec(ctx context.Context, spec hc.ExecSpec) (hc.ExecResult, error) {
	if spec.Timeout < 0 || spec.Timeout > 600 {
		return hc.ExecResult{}, &hc.Error{Code: -32602, Message: "timeout must be at most 600 seconds", Kind: "invalid_params"}
	}
	if spec.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(spec.Timeout*float64(time.Second)))
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, spec.Argv[0], spec.Argv[1:]...)
	cmd.Dir = spec.Cwd
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.excludesFile", "GIT_CONFIG_VALUE_0=/dev/null")
	for k, v := range spec.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	res := hc.ExecResult{}
	var ee *exec.ExitError
	if err := cmd.Run(); errors.As(err, &ee) {
		res.Code = ee.ExitCode()
		res.TimedOut = spec.Timeout > 0 && errors.Is(ctx.Err(), context.DeadlineExceeded)
	} else if err != nil {
		return res, err
	}
	res.Stdout, res.Stderr = out.Bytes(), errb.Bytes()
	return res, nil
}
