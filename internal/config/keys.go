package config

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"strings"
	"sync"
)

// Keys keeps API keys in their own file, readable only by you. A key is tied
// to the host it was entered for, so an imported setup can't send it elsewhere.
type Keys struct {
	mu   sync.Mutex
	path string
	m    map[string]savedKey
}
type savedKey struct {
	Host string `json:"host"`
	Key  string `json:"key"`
}

func OpenKeys(path string) (*Keys, error) {
	k := &Keys{path: path, m: map[string]savedKey{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return k, nil
	}
	if err != nil {
		return nil, err
	}
	return k, json.Unmarshal(b, &k.m)
}

func Host(a Agent) string {
	if a.Type == Anthropic && a.BaseURL == "" {
		return "api.anthropic.com"
	}
	u, err := url.Parse(a.BaseURL)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

func (k *Keys) Get(a Agent) string {
	k.mu.Lock()
	defer k.mu.Unlock()
	if s, ok := k.m[a.ID]; ok && a.IsAPI() && s.Host == Host(a) {
		return s.Key
	}
	return ""
}

func (k *Keys) Set(a Agent, key string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if key = strings.TrimSpace(key); key == "" {
		delete(k.m, a.ID)
	} else {
		k.m[a.ID] = savedKey{Host(a), key}
	}
	return Save(k.path, k.m, 0o600)
}

// Prune drops keys of agents that no longer exist.
func (k *Keys) Prune(c *Config) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	n := len(k.m)
	for id := range k.m {
		if _, ok := c.Agent(id); !ok {
			delete(k.m, id)
		}
	}
	if len(k.m) == n {
		return nil
	}
	return Save(k.path, k.m, 0o600)
}
