package agent

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"time"

	"github.com/devalier/brainline/internal/config"
)

// Status says whether an agent can work right now.
type Status struct {
	Ready   bool   `json:"ready"`
	Text    string `json:"text"`
	Version string `json:"version"`
}

// noSafeArea says what is missing before Claude Code can keep commands inside
// its safe area. Without it every command is refused, so better to say so now.
func noSafeArea(system string, look func(string) (string, error)) string {
	switch system {
	case "windows":
		return "Choose whether it may run commands. Windows has no safe area, except in WSL"
	case "linux":
		for _, p := range []string{"bwrap", "socat"} {
			if _, err := look(p); err != nil {
				return "Install bubblewrap and socat for its safe area, or change “May run commands”"
			}
		}
	}
	return ""
}

func capture(ctx context.Context, a config.Agent, bin string, args ...string) (string, error) {
	c, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(c, bin, args...)
	cmd.Env = appEnv(a)
	cmd.WaitDelay = time.Second
	b, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(b)), err
}

// Check looks without spending anything.
func Check(ctx context.Context, a config.Agent, hasKey bool) Status {
	if a.Type == config.Practice {
		return Status{true, "Built in, free", ""}
	}
	if a.IsAPI() {
		switch {
		case a.Model == "":
			return Status{false, "Choose a model", ""}
		case !a.Local && !hasKey:
			return Status{false, "Needs an API key", ""}
		case a.Local:
			c, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			if _, err := Models(c, a, ""); err != nil {
				return Status{false, "Its program isn't running", ""}
			}
			return Status{true, "Running", ""}
		}
		return Status{true, "Key saved", ""}
	}
	bin, err := Find(a.Command)
	if err != nil {
		return Status{false, "Not installed", ""}
	}
	s := Status{Ready: true, Text: "Installed"}
	if a.Type == config.Command {
		return s
	}
	if v, err := capture(ctx, a, bin, "--version"); err == nil {
		s.Version, _, _ = strings.Cut(v, "\n")
	}
	switch a.Type {
	case config.Claude:
		out, _ := capture(ctx, a, bin, "auth", "status")
		var m struct {
			In *bool `json:"loggedIn"`
		}
		if json.Unmarshal([]byte(out), &m) == nil && m.In != nil {
			if s.Ready, s.Text = *m.In, "Signed in"; !*m.In {
				s.Text = "Not signed in. Run claude in a terminal once"
			}
		}
		if miss := noSafeArea(OS, exec.LookPath); a.Run == "sandbox" && s.Ready && miss != "" {
			s.Ready, s.Text = false, miss
		}
	case config.Codex:
		out, err := capture(ctx, a, bin, "login", "status")
		if low := strings.ToLower(out); err != nil || strings.Contains(low, "not logged in") {
			s.Ready, s.Text = a.UseEnvKey, "Not signed in. Run codex in a terminal once"
		} else {
			s.Text = "Signed in"
		}
	case config.Antigravity:
		s.Text = "Installed. Sign-in is checked on first use"
	}
	return s
}
