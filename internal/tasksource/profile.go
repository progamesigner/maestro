package tasksource

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/pelletier/go-toml/v2"
)

const profilePrefix = "MAESTRO_MUNINN_"

var errProfile = errors.New("check the Muninn profile URL, agent, user and headers")

// Profiles lists usable profile names without running a credentials helper.
func Profiles(getenv func(string) string, environ []string) []string {
	names := map[string]bool{}
	for _, entry := range environ {
		key, value, ok := strings.Cut(entry, "=")
		name, match := strings.CutPrefix(key, profilePrefix)
		if ok && match && muninnProfileName.MatchString(name) {
			var p muninnProfile
			if json.Unmarshal([]byte(value), &p) == nil && p.valid() {
				names[name] = true
			}
		}
	}
	if getenv != nil && getenv(profilePrefix+"Codex") == "" {
		if _, _, err := codexProfile(getenv); err == nil {
			names["Codex"] = true
		}
	}
	return slices.Sorted(maps.Keys(names))
}

func resolveProfile(ctx context.Context, profile string, getenv func(string) string) (muninnProfile, error) {
	var p muninnProfile
	if getenv == nil || !muninnProfileName.MatchString(profile) {
		return p, errProfile
	}
	if raw := getenv(profilePrefix + profile); raw != "" || profile != "Codex" {
		if json.Unmarshal([]byte(raw), &p) != nil || !p.valid() {
			return muninnProfile{}, errProfile
		}
		return p, nil
	}
	p, helper, err := codexProfile(getenv)
	if err != nil || helper == "" {
		return p, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, helper)
	cmd.Dir = getenv("HOME")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	var headers map[string]string
	if err != nil || json.Unmarshal(out, &headers) != nil || len(headers) == 0 {
		return muninnProfile{}, errors.New("check the Codex Muninn headers helper")
	}
	if p.Headers == nil {
		p.Headers = headers
	} else {
		maps.Copy(p.Headers, headers)
	}
	return p, nil
}

type codexMuninn struct {
	Enabled *bool             `toml:"enabled"`
	URL     string            `toml:"url"`
	Headers map[string]string `toml:"http_headers"`
	Bearer  string            `toml:"bearer_token_env_var"`
	Helper  *string           `toml:"http_headers_helper"`
}

func codexProfile(getenv func(string) string) (muninnProfile, string, error) {
	home := getenv("HOME")
	config := trustedProfileFile(home, ".codex/config.toml", 0400)
	if config == "" {
		return muninnProfile{}, "", errProfile
	}
	var cfg struct {
		Servers struct {
			Muninn codexMuninn `toml:"muninn"`
		} `toml:"mcp_servers"`
	}
	data, err := os.ReadFile(config)
	if err != nil || toml.Unmarshal(data, &cfg) != nil {
		return muninnProfile{}, "", errProfile
	}
	server := cfg.Servers.Muninn
	p := muninnProfile{
		URL:     server.URL,
		Agent:   getenv("MUNINN_SCOPE_AGENT"),
		User:    getenv("MUNINN_SCOPE_USER"),
		Headers: server.Headers,
	}
	if !p.valid() || server.Enabled != nil && !*server.Enabled {
		return muninnProfile{}, "", errProfile
	}
	if server.Bearer != "" {
		token := getenv(server.Bearer)
		if strings.TrimSpace(token) == "" {
			return muninnProfile{}, "", errProfile
		}
		if p.Headers == nil {
			p.Headers = make(map[string]string)
		}
		p.Headers["Authorization"] = "Bearer " + token
	}
	if server.Helper == nil {
		return p, "", nil
	}
	helper := trustedProfileFile(home, ".local/bin/muninn-headers", 0100)
	if helper == "" || *server.Helper != helper {
		return muninnProfile{}, "", errProfile
	}
	return p, helper, nil
}

// Reject symlinks and directories where another user could replace the file.
func trustedProfileFile(home, relative string, required os.FileMode) string {
	if !filepath.IsAbs(home) || filepath.Clean(home) != home {
		return ""
	}
	path := home
	for {
		info, err := os.Lstat(path)
		if err != nil || info.Mode().Perm()&0022 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
			return ""
		}
		if relative == "" {
			if info.Mode().IsRegular() && info.Mode().Perm()&required == required {
				return path
			}
			return ""
		}
		if !info.IsDir() {
			return ""
		}
		part, rest, _ := strings.Cut(relative, "/")
		path = filepath.Join(path, part)
		relative = rest
	}
}
