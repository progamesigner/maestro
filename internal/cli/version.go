package cli

import (
	"fmt"
	"runtime"
	"runtime/debug"
)

// Version is set at build time: -ldflags "-X github.com/progamesigner/maestro/internal/cli.Version=v1".
var Version = "dev"

// readBuildInfo is debug.ReadBuildInfo, replaced in tests.
var readBuildInfo = debug.ReadBuildInfo

func init() { offline["version"] = (*runner).version }

// buildVersion is the stamped Version, else the module version Go recorded (go install, or a VCS build).
func buildVersion() string {
	if Version != "dev" {
		return Version
	}
	if bi, ok := readBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return Version
}

func (r *runner) version([]string) error {
	fmt.Fprintf(r.Stdout, "baton %s %s/%s\n", buildVersion(), runtime.GOOS, runtime.GOARCH)
	return nil
}
