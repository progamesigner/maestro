package cli

import (
	"runtime/debug"
	"testing"
)

func TestBuildVersion(t *testing.T) {
	oldV, oldRead := Version, readBuildInfo
	defer func() { Version, readBuildInfo = oldV, oldRead }()
	info := func(v string, ok bool) func() (*debug.BuildInfo, bool) {
		return func() (*debug.BuildInfo, bool) { return &debug.BuildInfo{Main: debug.Module{Version: v}}, ok }
	}
	for _, c := range []struct {
		stamped, module string
		ok              bool
		want            string
	}{
		{"v1.2.3", "v9.9.9", true, "v1.2.3"}, // make stamps it
		{"dev", "v1.4.0", true, "v1.4.0"},    // go install …@v1.4.0
		{"dev", "v0.0.0-20261213100000-3ce7da6abcde+dirty", true, "v0.0.0-20261213100000-3ce7da6abcde+dirty"},
		{"dev", "(devel)", true, "dev"},
		{"dev", "", true, "dev"},
		{"dev", "v1.4.0", false, "dev"},
	} {
		Version, readBuildInfo = c.stamped, info(c.module, c.ok)
		if got := buildVersion(); got != c.want {
			t.Errorf("stamped %q, module %q: %q, want %q", c.stamped, c.module, got, c.want)
		}
	}
}
