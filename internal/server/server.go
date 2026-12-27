// Package server shows the engine in a browser on this computer.
package server

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/devalier/brainline/internal/agent"
	"github.com/devalier/brainline/internal/config"
	"github.com/devalier/brainline/internal/engine"
)

// State is everything the screen needs when it opens.
type State struct {
	Config config.Config           `json:"config"`
	Status map[string]agent.Status `json:"status"`
	Keys   map[string]bool         `json:"keys"`
	Lines  []*engine.Line          `json:"lines"`
	OS     string                  `json:"os"`
	Dir    string                  `json:"dir"`
}

type Server struct {
	E    *engine.Engine
	Keys func(config.Agent) bool
	UI   fs.FS
	Dir  string

	mu    sync.Mutex
	dirty map[string]bool
	subs  map[chan []byte]bool
}

// Changed marks something to be sent. Many changes become one message.
func (s *Server) Changed(line string) {
	s.mu.Lock()
	if s.dirty == nil {
		s.dirty = map[string]bool{}
	}
	s.dirty[line] = true
	s.mu.Unlock()
}

// Pump sends what changed, a few times a second.
func (s *Server) Pump(stop <-chan struct{}) {
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		s.mu.Lock()
		d := s.dirty
		s.dirty = nil
		n := len(s.subs)
		s.mu.Unlock()
		if n == 0 || len(d) == 0 {
			continue
		}
		var out [][]byte
		if d[""] { // the setup changed, and with it who auto would choose
			st := s.state()
			b, _ := json.Marshal(map[string]any{"state": st})
			out = append(out, b)
		} else {
			for id := range d {
				b, _ := json.Marshal(map[string]any{"line": s.E.View(id)})
				out = append(out, b)
			}
		}
		s.mu.Lock()
		for ch := range s.subs {
			for _, b := range out {
				select {
				case ch <- b:
				default: // too slow: drop it, the browser reconnects and starts fresh
					delete(s.subs, ch)
					close(ch)
				}
				if !s.subs[ch] {
					break
				}
			}
		}
		s.mu.Unlock()
	}
}

func (s *Server) state() State {
	c := s.E.Config()
	keys := map[string]bool{}
	for _, a := range c.Agents {
		keys[a.ID] = s.Keys(a)
	}
	return State{c, s.E.Status(), keys, s.E.Views(), agent.OS, s.Dir}
}

func send(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		v = map[string]string{"error": err.Error()}
	}
	if v == nil {
		v = map[string]bool{"ok": true}
	}
	_ = json.NewEncoder(w).Encode(v)
}

func body[T any](w http.ResponseWriter, r *http.Request) (T, bool) {
	var v T
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&v); err != nil {
		send(w, nil, fmt.Errorf("that couldn't be read: %w", err))
		return v, false
	}
	return v, true
}

// guard lets only this computer's own Brainline page in. Agents can run
// commands here, so other websites must never reach this address.
func guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if !slices.Contains([]string{"localhost", "127.0.0.1", "::1", "[::1]"}, host) {
			http.Error(w, "Open Brainline at localhost.", http.StatusForbidden)
			return
		}
		if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
			http.Error(w, "Not allowed from another site.", http.StatusForbidden)
			return
		}
		if site := r.Header.Get("Sec-Fetch-Site"); strings.HasPrefix(r.URL.Path, "/api/") && (site == "cross-site" || site == "same-site") {
			http.Error(w, "Not allowed from another site.", http.StatusForbidden)
			return
		}
		if r.Method != "GET" && r.Header.Get("X-Brainline") == "" {
			http.Error(w, "Not allowed.", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'self'")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) Handler() http.Handler {
	m, e := http.NewServeMux(), s.E
	m.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) { send(w, s.state(), nil) })
	m.HandleFunc("GET /api/stream", s.stream)
	m.HandleFunc("PUT /api/config", func(w http.ResponseWriter, r *http.Request) {
		if c, ok := body[config.Config](w, r); ok {
			send(w, nil, e.SetConfig(c))
		}
	})
	m.HandleFunc("POST /api/check", func(w http.ResponseWriter, r *http.Request) { e.CheckAgents(r.Context()); send(w, nil, nil) })
	m.HandleFunc("PUT /api/agents/{id}/key", func(w http.ResponseWriter, r *http.Request) {
		if b, ok := body[struct {
			Key string `json:"key"`
		}](w, r); ok {
			send(w, nil, e.SetKey(r.PathValue("id"), b.Key))
		}
	})
	m.HandleFunc("GET /api/agents/{id}/models", func(w http.ResponseWriter, r *http.Request) {
		v, err := e.Models(r.Context(), r.PathValue("id"))
		send(w, v, err)
	})
	m.HandleFunc("POST /api/lines", func(w http.ResponseWriter, r *http.Request) {
		if b, ok := body[struct {
			Objective string `json:"objective"`
			Kind      string `json:"kind"`
			Folder    string `json:"folder"`
		}](w, r); ok {
			id, err := e.Create(b.Objective, b.Kind, b.Folder)
			send(w, map[string]string{"id": id}, err)
		}
	})
	m.HandleFunc("PUT /api/lines/{id}", func(w http.ResponseWriter, r *http.Request) {
		if b, ok := body[engine.Spec](w, r); ok {
			send(w, nil, e.Edit(r.PathValue("id"), b))
		}
	})
	m.HandleFunc("POST /api/lines/{id}/{do}", func(w http.ResponseWriter, r *http.Request) {
		b, ok := body[struct {
			From   string `json:"from"`
			Note   string `json:"note"`
			Ask    string `json:"ask"`
			Choice string `json:"choice"`
		}](w, r)
		if !ok {
			return
		}
		id := r.PathValue("id")
		switch r.PathValue("do") {
		case "start":
			send(w, nil, e.Start(id, b.From, b.Note))
		case "stop":
			send(w, nil, e.Stop(id))
		case "answer":
			send(w, nil, e.Answer(id, b.Ask, b.Choice, b.Note))
		case "archive":
			send(w, nil, e.Archive(id, true))
		case "restore":
			send(w, nil, e.Archive(id, false))
		case "copy":
			n, err := e.Copy(id)
			send(w, map[string]string{"id": n}, err)
		default:
			http.NotFound(w, r)
		}
	})
	m.HandleFunc("GET /api/lines/{id}/runs/{run}", func(w http.ResponseWriter, r *http.Request) {
		v, err := e.Run(r.PathValue("id"), r.PathValue("run"))
		send(w, v, err)
	})
	m.HandleFunc("GET /api/lines/{id}/events", func(w http.ResponseWriter, r *http.Request) {
		v, err := e.Events(r.PathValue("id"))
		if r.URL.Query().Has("download") && err == nil {
			w.Header().Set("Content-Type", "application/x-ndjson")
			w.Header().Set("Content-Disposition", `attachment; filename="brainline-`+path.Base(r.PathValue("id"))+`.jsonl"`)
			enc := json.NewEncoder(w)
			for _, x := range v {
				_ = enc.Encode(x)
			}
			return
		}
		send(w, v, err)
	})
	m.HandleFunc("GET /api/lines/{id}/at/{seq}", func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.ParseInt(r.PathValue("seq"), 10, 64)
		v, err := e.At(r.PathValue("id"), max(1, n))
		send(w, v, err)
	})
	m.HandleFunc("GET /api/lines/{id}/files", func(w http.ResponseWriter, r *http.Request) {
		v, err := e.Files(r.Context(), r.PathValue("id"), r.URL.Query().Get("run"))
		send(w, v, err)
	})
	m.HandleFunc("GET /api/lines/{id}/diff", func(w http.ResponseWriter, r *http.Request) {
		v, err := e.Diff(r.Context(), r.PathValue("id"), r.URL.Query().Get("run"), r.URL.Query().Get("file"))
		send(w, map[string]string{"text": v}, err)
	})
	m.HandleFunc("GET /api/lines/{id}/file", s.file)
	m.HandleFunc("GET /api/search", func(w http.ResponseWriter, r *http.Request) {
		v, err := e.Search(r.URL.Query().Get("q"))
		send(w, v, err)
	})
	m.HandleFunc("GET /api/folders", folders)
	files := http.FileServerFS(s.UI)
	m.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if _, err := fs.Stat(s.UI, strings.TrimPrefix(path.Clean(r.URL.Path), "/")); err != nil && r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		files.ServeHTTP(w, r)
	})
	return guard(m)
}

// file shows something an agent made. The sandbox rule stops any script in it
// from using Brainline.
func (s *Server) file(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("file")
	b, err := s.E.File(r.Context(), r.PathValue("id"), r.URL.Query().Get("run"), name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	t := mime.TypeByExtension(strings.ToLower(path.Ext(name)))
	if !strings.HasPrefix(t, "image/") && !strings.HasPrefix(t, "text/html") && !strings.HasPrefix(t, "application/pdf") {
		t = "text/plain; charset=utf-8"
	}
	w.Header().Set("Content-Type", t)
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'; img-src data:")
	_, _ = w.Write(b)
}

// folders helps you fill in a folder path.
func folders(w http.ResponseWriter, r *http.Request) {
	home, _ := os.UserHomeDir()
	p := r.URL.Query().Get("path")
	if p == "" {
		p = home + string(filepath.Separator)
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		p = home + p[1:]
	}
	dir, start := filepath.Split(p)
	out := []string{}
	list, _ := os.ReadDir(dir)
	for _, d := range list {
		n := d.Name()
		if d.IsDir() && strings.HasPrefix(strings.ToLower(n), strings.ToLower(start)) && (start != "" || !strings.HasPrefix(n, ".")) && len(out) < 40 {
			out = append(out, filepath.Join(dir, n))
		}
	}
	send(w, out, nil)
}

func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	ch := make(chan []byte, 256)
	s.mu.Lock()
	if s.subs == nil {
		s.subs = map[chan []byte]bool{}
	}
	s.subs[ch] = true
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.subs, ch); s.mu.Unlock() }()
	w.Header().Set("Content-Type", "text/event-stream")
	rc := http.NewResponseController(w)
	first, _ := json.Marshal(map[string]any{"state": s.state()})
	fmt.Fprintf(w, "data: %s\n\n", first)
	_ = rc.Flush()
	beat := time.NewTicker(15 * time.Second)
	defer beat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-beat.C:
			fmt.Fprint(w, ": still here\n\n")
		case b, ok := <-ch:
			if !ok {
				return
			}
			fmt.Fprintf(w, "data: %s\n\n", b)
		}
		if rc.Flush() != nil {
			return
		}
	}
}
