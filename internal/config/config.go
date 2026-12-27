// Package config holds everything a person can change: agents, kinds of work,
// steps, limits. It is saved as one plain JSON file. API keys live elsewhere.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

// Agent types.
const (
	Claude      = "claude"
	Codex       = "codex"
	Antigravity = "antigravity"
	Command     = "command"
	OpenAI      = "openai" // any service or local program with an OpenAI-style API
	Anthropic   = "anthropic"
	Practice    = "practice" // built-in stand-in, free, for trying Brainline out
)

// Step types.
const (
	Work   = "work"
	Review = "review"
	Test   = "command"
	You    = "you"
)

type Agent struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Company    string   `json:"company"`
	Type       string   `json:"type"`
	Command    string   `json:"command"`
	Args       []string `json:"args"`
	Model      string   `json:"model"`
	BaseURL    string   `json:"baseUrl"`
	PriceIn    float64  `json:"priceIn"`  // dollars per million tokens
	PriceOut   float64  `json:"priceOut"` // dollars per million tokens
	GoodAt     []string `json:"goodAt"`
	Fit        int      `json:"fit"`  // 1 to 5, your rating
	Edit       string   `json:"edit"` // allow, ask, deny
	Run        string   `json:"run"`  // allow, sandbox, ask, deny
	Net        string   `json:"net"`  // allow, ask, deny
	MaxMinutes int      `json:"maxMinutes"`
	Local      bool     `json:"local"`
	UseEnvKey  bool     `json:"useEnvKey"` // let the app use an API key from the environment instead of your plan
	Thinking   bool     `json:"thinking"`
	Enabled    bool     `json:"enabled"`
}

// Billing says who pays: plan, metered, free or unknown.
func (a Agent) Billing() string {
	switch a.Type {
	case Claude, Codex, Antigravity:
		if a.UseEnvKey {
			return "metered"
		}
		return "plan"
	case Practice:
		return "free"
	case Command:
		return "unknown"
	}
	if a.Local {
		return "free"
	}
	return "metered"
}

func (a Agent) IsAPI() bool { return a.Type == OpenAI || a.Type == Anthropic }
func (a Agent) IsApp() bool {
	return a.Type == Claude || a.Type == Codex || a.Type == Antigravity || a.Type == Command
}

type Step struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Type         string   `json:"type"`
	Skill        string   `json:"skill"`
	Instructions string   `json:"instructions"`
	Agents       []string `json:"agents"` // empty means auto
	Mode         string   `json:"mode"`   // together or versions
	Command      string   `json:"command"`
	OnFail       string   `json:"onFail"` // step to go back to
	MaxRetries   int      `json:"maxRetries"`
	AskAfter     bool     `json:"askAfter"`
	DoubleCheck  bool     `json:"doubleCheck"` // only runs when double-check is on
	Lead         bool     `json:"lead"`
	Main         bool     `json:"main"`
	When         string   `json:"when"` // empty, or "fail": only after a failed review
}

type Kind struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Color         string   `json:"color"`
	Done          string   `json:"done"`
	Words         []string `json:"words"` // words in an objective that suggest this kind
	DoubleCheck   bool     `json:"doubleCheck"`
	RepeatMinutes int      `json:"repeatMinutes"`
	Steps         []Step   `json:"steps"`
}

type Settings struct {
	MaxRunning int     `json:"maxRunning"` // agents working at the same time
	Pick       string  `json:"pick"`       // fit, cost or local
	SpendLimit float64 `json:"spendLimit"` // dollars per line, 0 for none
	MaxMinutes int     `json:"maxMinutes"` // per agent run
	MaxRuns    int     `json:"maxRuns"`    // agent runs per line before asking
}

type Config struct {
	Version  int      `json:"version"`
	Settings Settings `json:"settings"`
	Agents   []Agent  `json:"agents"`
	Kinds    []Kind   `json:"kinds"`
}

func (c *Config) Agent(id string) (Agent, bool) {
	for _, a := range c.Agents {
		if a.ID == id {
			return a, true
		}
	}
	return Agent{}, false
}

var Colors = []string{"blue", "rose", "gold", "teal", "orange", "violet", "green", "grey"}
var idRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,59}$`)

func one(field, v string, ok ...string) error {
	if !slices.Contains(ok, v) {
		return fmt.Errorf("%s is %q; it must be one of %s", field, v, strings.Join(ok, ", "))
	}
	return nil
}

// Validate fills in safe defaults and rejects anything the engine could not run.
func (c *Config) Validate() error {
	s := &c.Settings
	if s.MaxRunning < 1 || s.MaxRunning > 64 {
		return errors.New("agents at once must be between 1 and 64")
	}
	if s.SpendLimit < 0 {
		return errors.New("the spending limit can't be negative")
	}
	if s.MaxMinutes < 1 {
		s.MaxMinutes = 30
	}
	if s.MaxRuns < 1 {
		s.MaxRuns = 30
	}
	if err := one("agent choice", s.Pick, "fit", "cost", "local"); err != nil {
		return err
	}
	seen := map[string]bool{}
	for i := range c.Agents {
		if err := c.Agents[i].validate(); err != nil {
			return fmt.Errorf("agent %q: %w", c.Agents[i].Name, err)
		}
		if seen[c.Agents[i].ID] {
			return fmt.Errorf("two agents share the id %q", c.Agents[i].ID)
		}
		seen[c.Agents[i].ID] = true
	}
	kinds := map[string]bool{}
	for i := range c.Kinds {
		k := &c.Kinds[i]
		if !idRe.MatchString(k.ID) || kinds[k.ID] {
			return fmt.Errorf("kind %q needs its own id", k.Name)
		}
		kinds[k.ID] = true
		if strings.TrimSpace(k.Name) == "" {
			return errors.New("every kind needs a name")
		}
		if !slices.Contains(Colors, k.Color) {
			k.Color = "grey"
		}
		if k.Words == nil {
			k.Words = []string{}
		}
		if err := ValidateSteps(k.Steps); err != nil {
			return fmt.Errorf("kind %q: %w", k.Name, err)
		}
	}
	if len(c.Kinds) == 0 {
		return errors.New("keep at least one kind of work")
	}
	return nil
}

func (a *Agent) validate() error {
	if !idRe.MatchString(a.ID) {
		return errors.New("needs an id of small letters, digits and dashes")
	}
	if a.Name = strings.TrimSpace(a.Name); a.Name == "" {
		return errors.New("needs a name")
	}
	if err := one("type", a.Type, Claude, Codex, Antigravity, Command, OpenAI, Anthropic, Practice); err != nil {
		return err
	}
	for _, p := range []*string{&a.Edit, &a.Run, &a.Net} {
		if *p == "" {
			*p = "deny"
		}
		if err := one("permission", *p, "allow", "sandbox", "ask", "deny"); err != nil {
			return err
		}
	}
	if a.IsAPI() && a.BaseURL != "" {
		u, err := url.Parse(a.BaseURL)
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
			return errors.New("the address must start with https:// or http://")
		}
		if u.Scheme == "http" && !a.Local {
			return errors.New("use https for a service that isn't on your computer")
		}
	}
	if a.Type == OpenAI && a.BaseURL == "" {
		return errors.New("needs an address")
	}
	if a.Type == Command && strings.TrimSpace(a.Command) == "" {
		return errors.New("needs a command")
	}
	if a.PriceIn < 0 || a.PriceOut < 0 {
		return errors.New("a price can't be negative")
	}
	a.Fit = min(5, max(1, a.Fit))
	if a.GoodAt == nil {
		a.GoodAt = []string{}
	}
	if a.Args == nil {
		a.Args = []string{}
	}
	return nil
}

func ValidateSteps(steps []Step) error {
	if len(steps) == 0 {
		return errors.New("needs at least one step")
	}
	ids := map[string]int{}
	for i := range steps {
		s := &steps[i]
		if !idRe.MatchString(s.ID) {
			return fmt.Errorf("step %q needs an id", s.Name)
		}
		if _, dup := ids[s.ID]; dup {
			return fmt.Errorf("two steps share the id %q", s.ID)
		}
		ids[s.ID] = i
		if strings.TrimSpace(s.Name) == "" {
			return errors.New("every step needs a name")
		}
		if err := one("step type", s.Type, Work, Review, Test, You); err != nil {
			return err
		}
		if s.Mode == "" {
			s.Mode = "together"
		}
		if err := one("step mode", s.Mode, "together", "versions"); err != nil {
			return err
		}
		if s.Agents == nil {
			s.Agents = []string{}
		}
		s.MaxRetries = min(20, max(0, s.MaxRetries))
	}
	for i, s := range steps {
		if s.OnFail != "" {
			if j, ok := ids[s.OnFail]; !ok || j >= i {
				return fmt.Errorf("step %q must go back to an earlier step", s.Name)
			}
		}
	}
	return nil
}

// Save writes through a temporary file so a crash can't leave half a file.
func Save(path string, v any, mode os.FileMode) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(mode); err != nil && runtime.GOOS != "windows" {
		f.Close()
		return err
	}
	if _, err = f.Write(append(b, '\n')); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// Load reads the file, or writes the defaults when there is none yet.
func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		c := Default()
		if err := c.Validate(); err != nil {
			return nil, err
		}
		return c, Save(path, c, 0o600)
	}
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("%s can't be read: %w", path, err)
	}
	if err := c.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &c, nil
}
