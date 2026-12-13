package cli

import (
	"fmt"
	"runtime"
)

// Version is set at build time: -ldflags "-X github.com/progamesigner/maestro/internal/cli.Version=v1".
var Version = "dev"

func init() { offline["version"] = (*runner).version }

func (r *runner) version([]string) error {
	fmt.Fprintf(r.Stdout, "baton %s %s/%s\n", Version, runtime.GOOS, runtime.GOARCH)
	return nil
}
