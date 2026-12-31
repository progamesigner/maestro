package tasksource

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func profileFile(t *testing.T, path, data string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
}

const profileConfig = `[mcp_servers.muninn]
url = "https://example.invalid/mcp"
http_headers = { X-Test = "private" }
`

func TestProfiles(t *testing.T) {
	home := t.TempDir()
	env := map[string]string{"HOME": home, "MUNINN_SCOPE_AGENT": "writer", "MUNINN_SCOPE_USER": "reader", "TOKEN": "private"}
	get := func(k string) string { return env[k] }
	profileFile(t, filepath.Join(home, ".codex/config.toml"), profileConfig+`bearer_token_env_var = "TOKEN"`, 0600)
	const raw = `{"url":"https://env.invalid","agent":"a","user":"u"}`
	env["MAESTRO_MUNINN_Team"] = raw
	entries := []string{"MAESTRO_MUNINN_Team=" + raw, "MAESTRO_MUNINN_1=" + raw, "OTHER=" + raw}
	if got := Profiles(get, entries); !slices.Equal(got, []string{"Codex", "Team"}) {
		t.Fatal(got)
	}
	p, err := resolveProfile(t.Context(), "Codex", get)
	if err != nil || p.Agent != "writer" || p.User != "reader" || p.Headers["Authorization"] != "Bearer private" || p.Headers["X-Test"] != "private" {
		t.Fatal("missing Codex scope or auth", err)
	}
	delete(env, "TOKEN")
	if _, err := resolveProfile(t.Context(), "Codex", get); err == nil {
		t.Fatal("missing bearer accepted")
	}
	env["MAESTRO_MUNINN_Codex"] = raw
	if p, err := resolveProfile(t.Context(), "Codex", get); err != nil || p.Agent != "a" || p.Headers != nil {
		t.Fatal("override failed", err)
	}
	if got := Profiles(get, append(entries, "MAESTRO_MUNINN_Codex="+raw)); !slices.Equal(got, []string{"Codex", "Team"}) {
		t.Fatal(got)
	}
}

func TestProfileHelper(t *testing.T) {
	home := t.TempDir()
	helper := filepath.Join(home, ".local/bin/muninn-headers")
	marker := filepath.Join(home, "ran")
	profileFile(t, helper, fmt.Sprintf("#!/bin/sh\necho ran > %q\necho '{\"Authorization\":\"private\"}'\n", marker), 0700)
	config := filepath.Join(home, ".codex/config.toml")
	data := profileConfig + fmt.Sprintf("http_headers_helper = %q\n", helper)
	profileFile(t, config, data, 0600)
	env := map[string]string{"HOME": home, "MUNINN_SCOPE_AGENT": "writer", "MUNINN_SCOPE_USER": "reader"}
	get := func(k string) string { return env[k] }
	if got := Profiles(get, nil); !slices.Equal(got, []string{"Codex"}) {
		t.Fatal(got)
	}
	reject := func() {
		t.Helper()
		if _, err := resolveProfile(t.Context(), "Codex", get); err == nil || strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), home) {
			t.Fatal("missing or unsafe error")
		}
	}
	for _, key := range []string{"MUNINN_SCOPE_AGENT", "MUNINN_SCOPE_USER"} {
		v := env[key]
		delete(env, key)
		reject()
		env[key] = v
	}
	for _, bad := range []string{strings.Replace(data, "https:", "http:", 1), strings.Replace(data, helper, helper+" --unsafe", 1), data + "private = [", data + "enabled=false"} {
		profileFile(t, config, bad, 0600)
		reject()
	}
	profileFile(t, config, data, 0600)
	for _, file := range []string{config, helper, filepath.Dir(helper), filepath.Dir(config)} {
		if err := os.Chmod(file, 0777); err != nil {
			t.Fatal(err)
		}
		reject()
		if err := os.Chmod(file, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("premature execution")
	}
	p, err := resolveProfile(t.Context(), "Codex", get)
	if err != nil || p.Headers["Authorization"] != "private" || p.Headers["X-Test"] != "private" {
		t.Fatal("helper failed", err)
	}
	profileFile(t, helper, "#!/bin/sh\necho private >&2\nexit 1\n", 0700)
	reject()
	profileFile(t, helper, "#!/bin/sh\necho private\n", 0700)
	reject()
}

func TestProfileTrust(t *testing.T) {
	home, repo := t.TempDir(), t.TempDir()
	t.Chdir(repo)
	env := map[string]string{"HOME": home, "CODEX_HOME": filepath.Join(repo, ".codex"), "MUNINN_SCOPE_AGENT": "writer", "MUNINN_SCOPE_USER": "reader"}
	get := func(key string) string { return env[key] }
	reject := func() {
		t.Helper()
		if len(Profiles(get, nil)) != 0 {
			t.Fatal("listed untrusted or unusable profile")
		}
		if _, err := resolveProfile(t.Context(), "Codex", get); err == nil {
			t.Fatal("resolved untrusted or unusable profile")
		}
	}
	profileFile(t, filepath.Join(repo, ".codex/config.toml"), profileConfig, 0600)
	reject()
	if err := os.Symlink(env["CODEX_HOME"], filepath.Join(home, ".codex")); err != nil {
		t.Fatal(err)
	}
	reject()
	home = t.TempDir()
	env["HOME"] = home
	helper := filepath.Join(home, ".local/bin/muninn-headers")
	profileFile(t, filepath.Join(home, ".codex/config.toml"), profileConfig+fmt.Sprintf("http_headers_helper = %q\n", helper), 0600)
	profileFile(t, helper, "", 0600)
	reject()
}
