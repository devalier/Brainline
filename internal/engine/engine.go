package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/devalier/brainline/internal/agent"
	"github.com/devalier/brainline/internal/config"
	"github.com/devalier/brainline/internal/store"
)

type Engine struct {
	mu      sync.Mutex
	store   *store.Store
	dir     string
	cfg     *config.Config
	keys    *config.Keys
	lines   map[string]*Line
	drivers map[string]*driver
	status  map[string]agent.Status
	busy    int
	free    *sync.Cond
	changed func(line string) // called with "" when the setup changed
	closing bool
	wg      sync.WaitGroup
}

type driver struct {
	cancel  context.CancelCauseFunc
	done    chan struct{}
	answers map[string]chan answer
	always  map[string]bool // permissions you gave for the whole line
}

var (
	errStop     = errors.New("stopped by you")
	errShutdown = errors.New("Brainline was closed")
	errTime     = errors.New("it took longer than the time limit")
)

func Open(dir string, changed func(string)) (*Engine, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	cfg, err := config.Load(filepath.Join(dir, "config.json"))
	if err != nil {
		return nil, err
	}
	keys, err := config.OpenKeys(filepath.Join(dir, "keys.json"))
	if err != nil {
		return nil, err
	}
	st, err := store.Open(filepath.Join(dir, "brainline.db"))
	if err != nil {
		return nil, err
	}
	e := &Engine{store: st, dir: dir, cfg: cfg, keys: keys, lines: map[string]*Line{}, drivers: map[string]*driver{}, status: map[string]agent.Status{}, changed: changed}
	e.free = sync.NewCond(&e.mu)
	events, err := st.Events("", 0)
	if err != nil {
		return nil, err
	}
	for _, ev := range events {
		l := e.lines[ev.Line]
		if l == nil {
			l = &Line{}
			e.lines[ev.Line] = l
		}
		apply(l, ev)
	}
	e.CheckAgents(context.Background())
	e.recover()
	return e, nil
}

// recover continues lines that were only waiting. Lines that were in the
// middle of work stop, and you choose when to go on.
func (e *Engine) recover() {
	for id, l := range e.lines {
		if l.Status != "running" && l.Status != "resting" {
			continue
		}
		resting, next := l.Status == "resting", l.NextAt
		waiting := false
		for _, st := range l.Spec.Active() {
			waiting = waiting || st.ID == l.At && st.Type == config.You
		}
		e.append(id, "line.stopped", entered{Text: "Brainline was closed while this was running."})
		if resting {
			e.launch(id, "", next)
		} else if waiting {
			e.launch(id, l.At, 0)
		}
	}
}

func (e *Engine) Close() {
	e.mu.Lock()
	e.closing = true
	for _, d := range e.drivers {
		d.cancel(errShutdown)
	}
	e.free.Broadcast()
	e.mu.Unlock()
	e.wg.Wait()
	e.store.Close()
}

// append writes to the log first, then changes the line.
func (e *Engine) append(line, typ string, data any) {
	e.mu.Lock()
	err := e.appendLocked(line, typ, data)
	e.mu.Unlock()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Brainline can't write its log:", err)
	}
	e.changed(line)
}

func (e *Engine) appendLocked(line, typ string, data any) error {
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	ev := store.Event{Line: line, TS: now(), Type: typ, Data: b}
	if err := e.store.Append(&ev); err != nil {
		return err
	}
	l := e.lines[line]
	if l == nil {
		l = &Line{}
		e.lines[line] = l
	}
	apply(l, ev)
	return nil
}

func newID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ---- Setup

func (e *Engine) Config() config.Config {
	e.mu.Lock()
	defer e.mu.Unlock()
	var c config.Config
	b, _ := json.Marshal(e.cfg)
	_ = json.Unmarshal(b, &c)
	return c
}

func (e *Engine) SetConfig(c config.Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	e.mu.Lock()
	err := config.Save(filepath.Join(e.dir, "config.json"), &c, 0o600)
	if err == nil {
		e.cfg = &c
		e.free.Broadcast()
	}
	e.mu.Unlock()
	if err != nil {
		return err
	}
	if err := e.keys.Prune(&c); err != nil {
		return err
	}
	e.changed("")
	go e.CheckAgents(context.Background())
	return nil
}

func (e *Engine) agent(id string) (config.Agent, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if a, ok := e.cfg.Agent(id); ok {
		return a, nil
	}
	return config.Agent{}, errors.New("that agent no longer exists")
}

// HasKey says whether a key is saved for the agent's current address.
func (e *Engine) HasKey(a config.Agent) bool { return e.keys.Get(a) != "" }

func (e *Engine) SetKey(id, key string) error {
	a, err := e.agent(id)
	if err != nil {
		return err
	}
	if !a.IsAPI() {
		return errors.New("this agent doesn't use a key")
	}
	if err := e.keys.Set(a, key); err != nil {
		return err
	}
	go e.CheckAgents(context.Background())
	return nil
}

func (e *Engine) Models(ctx context.Context, id string) ([]string, error) {
	a, err := e.agent(id)
	if err != nil {
		return nil, err
	}
	return agent.Models(ctx, a, e.keys.Get(a))
}

// CheckAgents looks at every agent at the same time.
func (e *Engine) CheckAgents(ctx context.Context) {
	c := e.Config()
	out := make([]agent.Status, len(c.Agents))
	var wg sync.WaitGroup
	for i, a := range c.Agents {
		wg.Go(func() { out[i] = agent.Check(ctx, a, e.keys.Get(a) != "") })
	}
	wg.Wait()
	e.mu.Lock()
	e.status = map[string]agent.Status{}
	for i, a := range c.Agents {
		e.status[a.ID] = out[i]
	}
	e.mu.Unlock()
	e.changed("")
}

func (e *Engine) Status() map[string]agent.Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	m := map[string]agent.Status{}
	for k, v := range e.status {
		m[k] = v
	}
	return m
}

// ---- Lines

func (e *Engine) Create(objective, kind, folder string) (string, error) {
	e.mu.Lock()
	var s *Spec
	for _, k := range e.cfg.Kinds {
		if k.ID == kind {
			s = &Spec{Objective: strings.TrimSpace(objective), KindID: k.ID, KindName: k.Name, Color: k.Color, Done: k.Done, Folder: strings.TrimSpace(folder),
				DoubleCheck: k.DoubleCheck, Pick: e.cfg.Settings.Pick, SpendLimit: e.cfg.Settings.SpendLimit, RepeatMinutes: k.RepeatMinutes, Steps: slices.Clone(k.Steps)}
		}
	}
	e.mu.Unlock()
	if s == nil {
		return "", errors.New("choose a kind of work")
	}
	return e.CreateFrom(*s)
}

func (e *Engine) CreateFrom(s Spec) (string, error) {
	if err := checkSpec(&s); err != nil {
		return "", err
	}
	id := newID()
	e.append(id, "line.created", s)
	return id, nil
}

func checkSpec(s *Spec) error {
	if s.Objective = strings.TrimSpace(s.Objective); s.Objective == "" {
		return errors.New("say what you want to achieve")
	}
	if s.SpendLimit < 0 || s.RepeatMinutes < 0 {
		return errors.New("limits can't be negative")
	}
	if !slices.Contains([]string{"fit", "cost", "local"}, s.Pick) {
		s.Pick = "fit"
	}
	return config.ValidateSteps(s.Steps)
}

func (e *Engine) get(id string) (*Line, error) {
	if l := e.lines[id]; l != nil && l.ID != "" {
		return l, nil
	}
	return nil, errors.New("that line doesn't exist")
}

func (e *Engine) Edit(id string, s Spec) error {
	if err := checkSpec(&s); err != nil {
		return err
	}
	e.mu.Lock()
	l, err := e.get(id)
	if err == nil && l.Status != "draft" && l.Status != "stopped" {
		err = errors.New("stop the line before changing it")
	}
	if err == nil && l.Work.Path != "" && s.Folder != l.Spec.Folder {
		err = errors.New("the folder can't change after work began. Copy the line instead")
	}
	if err == nil {
		err = e.appendLocked(id, "line.edited", s)
	}
	e.mu.Unlock()
	e.changed(id)
	return err
}

func (e *Engine) ready(id string) bool { return e.status[id].Ready }

var errNotReady = errors.New("")

// Start begins a draft, or continues a stopped line from the given step. If an
// agent wasn't ready it looks once more, since you may just have signed in.
func (e *Engine) Start(id, from, note string) error {
	err := e.start(id, from, note)
	if errors.Is(err, errNotReady) {
		e.CheckAgents(context.Background())
		err = e.start(id, from, note)
	}
	return err
}

func (e *Engine) start(id, from, note string) error {
	e.mu.Lock()
	l, err := e.get(id)
	if err == nil && l.Status != "draft" && l.Status != "stopped" && l.Status != "done" {
		err = errors.New("this line is already running")
	}
	if err == nil && e.drivers[id] != nil {
		err = errors.New("this line is still stopping. Try again in a moment")
	}
	if err != nil {
		e.mu.Unlock()
		return err
	}
	picks, _ := Pick(l.Spec, e.cfg, e.ready)
	for _, st := range l.Spec.Active() {
		if st.Type != config.Work && st.Type != config.Review {
			continue
		}
		if len(picks[st.ID]) == 0 {
			err = fmt.Errorf("no agent is ready for the step %q%w", st.Name, errNotReady)
		}
		for _, a := range picks[st.ID] {
			if !e.ready(a) {
				ag, _ := e.cfg.Agent(a)
				err = fmt.Errorf("%s isn't ready: %s%w", ag.Name, e.status[a].Text, errNotReady)
			}
		}
	}
	if from == "" && l.Status == "stopped" {
		from = l.At
	}
	if from != "" && !slices.ContainsFunc(l.Spec.Active(), func(s config.Step) bool { return s.ID == from }) {
		from = ""
	}
	e.mu.Unlock()
	if err != nil {
		return err
	}
	if note = strings.TrimSpace(note); note != "" {
		e.append(id, "line.note", entered{Text: note})
	}
	return e.launch(id, from, 0)
}

func (e *Engine) launch(id, from string, rest int64) error {
	e.mu.Lock()
	l, err := e.get(id)
	if err != nil || e.closing || e.drivers[id] != nil {
		e.mu.Unlock()
		return errors.Join(err, errors.New("this line can't start now"))
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	d := &driver{cancel: cancel, done: make(chan struct{}), answers: map[string]chan answer{}, always: map[string]bool{}}
	picks, why := Pick(l.Spec, e.cfg, e.ready)
	if err := e.appendLocked(id, "line.started", started{l.Spec, picks, why}); err != nil {
		e.mu.Unlock()
		cancel(err)
		return err
	}
	e.drivers[id] = d
	e.mu.Unlock()
	e.changed(id)
	e.wg.Go(func() {
		err := e.drive(ctx, d, id, from, rest)
		switch {
		case errors.Is(err, errShutdown): // recover() deals with it next time
		case errors.Is(err, errStop):
			e.append(id, "line.stopped", entered{Text: "Stopped by you."})
		case err != nil:
			e.append(id, "line.stopped", entered{Text: err.Error()})
		default:
			e.append(id, "line.done", entered{})
		}
		cancel(nil)
		e.mu.Lock()
		delete(e.drivers, id)
		e.mu.Unlock()
		close(d.done)
	})
	return nil
}

func (e *Engine) Stop(id string) error {
	e.mu.Lock()
	d := e.drivers[id]
	if d != nil {
		d.cancel(errStop)
		e.free.Broadcast()
	}
	e.mu.Unlock()
	if d == nil {
		return errors.New("this line isn't running")
	}
	select {
	case <-d.done:
	case <-time.After(15 * time.Second):
		return errors.New("the agent is slow to stop. Brainline is still ending it")
	}
	return nil
}

func (e *Engine) Archive(id string, on bool) error {
	e.mu.Lock()
	l, err := e.get(id)
	if err == nil && on && e.drivers[id] != nil {
		err = errors.New("stop the line first")
	}
	if err == nil && l.Archived != on {
		t := "line.archived"
		if !on {
			t = "line.restored"
		}
		err = e.appendLocked(id, t, entered{})
	}
	e.mu.Unlock()
	e.changed(id)
	return err
}

func (e *Engine) Copy(id string) (string, error) {
	e.mu.Lock()
	l, err := e.get(id)
	if err != nil {
		e.mu.Unlock()
		return "", err
	}
	s := l.Spec
	e.mu.Unlock()
	return e.CreateFrom(s)
}

// Answer passes your decision to the line that is waiting for it.
func (e *Engine) Answer(id, ask, choice, said string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	l, err := e.get(id)
	if err != nil {
		return err
	}
	d := e.drivers[id]
	for _, a := range l.Asks {
		if a.ID != ask || a.Answered != 0 || d == nil || d.answers[ask] == nil {
			continue
		}
		if !slices.ContainsFunc(a.Options, func(o Option) bool { return o.ID == choice }) {
			return errors.New("that isn't one of the choices")
		}
		select {
		case d.answers[ask] <- answer{ID: ask, Choice: choice, Said: strings.TrimSpace(said)}:
			return nil
		default:
		}
	}
	return errors.New("that question was already settled")
}

// ---- Reading

// View is a line without its long texts, small enough to send often.
func (e *Engine) View(id string) *Line {
	e.mu.Lock()
	defer e.mu.Unlock()
	l, err := e.get(id)
	if err != nil {
		return nil
	}
	v := trim(l)
	if l.Status == "draft" || l.Status == "stopped" {
		v.Picks, v.Why = Pick(l.Spec, e.cfg, e.ready)
	}
	return v
}

func trim(l *Line) *Line {
	v := *l
	v.Runs = make([]*Run, len(l.Runs))
	for i, r := range l.Runs {
		c := *r
		c.Output, c.Error, c.Last = short(r.Output, 280), short(r.Error, 500), short(r.Last, 200)
		c.Activity = buckets(r, 140)
		c.Problems = slices.Clone(r.Problems)
		v.Runs[i] = &c
	}
	v.Asks = make([]*Ask, len(l.Asks))
	for i, a := range l.Asks {
		c := *a
		v.Asks[i] = &c
	}
	v.Notes = slices.Clone(l.Notes)
	return &v
}

// buckets squeezes any run into at most n points, keeping its shape.
func buckets(r *Run, n int) [][2]int {
	if len(r.Activity) == 0 {
		return [][2]int{}
	}
	size := r.Activity[len(r.Activity)-1][0]/n + 1
	out := [][2]int{}
	for _, a := range r.Activity {
		k := a[0] / size * size
		if m := len(out); m > 0 && out[m-1][0] == k {
			out[m-1][1] = max(out[m-1][1], a[1])
		} else {
			out = append(out, [2]int{k, a[1]})
		}
	}
	return out
}

func (e *Engine) Views() []*Line {
	e.mu.Lock()
	ids := make([]string, 0, len(e.lines))
	for id, l := range e.lines {
		if l.ID != "" {
			ids = append(ids, id)
		}
	}
	slices.SortFunc(ids, func(a, b string) int { return int(e.lines[a].Created - e.lines[b].Created) })
	e.mu.Unlock()
	out := make([]*Line, 0, len(ids))
	for _, id := range ids {
		out = append(out, e.View(id))
	}
	return out
}

func (e *Engine) Events(id string) ([]store.Event, error) { return e.store.Events(id, 0) }
func (e *Engine) Search(q string) ([]store.Event, error)  { return e.store.Search(q, 200) }

func (e *Engine) At(id string, seq int64) (*Line, error) {
	ev, err := e.store.Events(id, seq)
	if err != nil || len(ev) == 0 {
		return nil, errors.Join(err, errors.New("nothing had happened yet"))
	}
	return trim(Replay(ev)), nil
}

type RunDetail struct {
	Run    Run           `json:"run"`
	Events []store.Event `json:"events"`
}

func (e *Engine) Run(id, run string) (*RunDetail, error) {
	e.mu.Lock()
	l, err := e.get(id)
	if err != nil {
		e.mu.Unlock()
		return nil, err
	}
	d := &RunDetail{Run: *l.run(run), Events: []store.Event{}}
	d.Run.Activity = nil
	e.mu.Unlock()
	if d.Run.ID == "" {
		return nil, errors.New("that run doesn't exist")
	}
	all, err := e.store.Events(id, 0)
	for _, ev := range all {
		if slices.Contains([]string{"run.action", "run.reasoning", "run.text", "run.notice", "run.prompt"}, ev.Type) && read[runDelta](ev).Run == run {
			d.Events = append(d.Events, ev)
		}
	}
	return d, err
}

func (e *Engine) work(id, run string) (Work, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	l, err := e.get(id)
	if err != nil {
		return Work{}, err
	}
	if l.Work.Path == "" {
		return Work{}, errors.New("no work yet")
	}
	w := l.Work
	if r := l.run(run).Repo; r != "" {
		w.Repo = r
	}
	return w, nil
}

type File struct {
	Name   string `json:"name"`
	Status string `json:"status"` // added, changed, deleted
}

// Files lists what the line has changed, as of the last saved step.
func (e *Engine) Files(ctx context.Context, id, run string) ([]File, error) {
	w, err := e.work(id, run)
	if err != nil {
		return []File{}, nil
	}
	out, err := git(ctx, w.Repo, "diff", "--name-status", "--no-renames", "-z", w.Base, "HEAD")
	if err != nil {
		return nil, err
	}
	f, files := strings.Split(out, "\x00"), []File{}
	for i := 0; i+1 < len(f) && len(files) < 500; i += 2 {
		s := map[string]string{"A": "added", "D": "deleted"}[f[i]]
		if s == "" {
			s = "changed"
		}
		files = append(files, File{f[i+1], s})
	}
	return files, nil
}

func (e *Engine) Diff(ctx context.Context, id, run, file string) (string, error) {
	w, err := e.work(id, run)
	if err != nil {
		return "", err
	}
	out, err := git(ctx, w.Repo, "diff", "--no-ext-diff", "--no-textconv", w.Base, "HEAD", "--", ":(literal)"+file)
	return short(out, 400000), err
}

func (e *Engine) File(ctx context.Context, id, run, file string) ([]byte, error) {
	w, err := e.work(id, run)
	if err != nil {
		return nil, err
	}
	out, err := git(ctx, w.Repo, "show", "HEAD:"+filepath.ToSlash(filepath.Clean(file)))
	return []byte(out), err
}
