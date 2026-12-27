package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/devalier/brainline/internal/agent"
	"github.com/devalier/brainline/internal/config"
)

// trip is one journey of a line from start to finish.
type trip struct {
	e     *Engine
	d     *driver
	id    string
	steps []config.Step
	fix   []string       // problems the next work step must solve
	notes []string       // your notes for the next step only
	fails map[string]int // failed checks per step since you last decided
	runs  atomic.Int32
	last  string // the latest verdict
	picks map[string][]string
}

func (e *Engine) snapshot(id string) Line {
	e.mu.Lock()
	defer e.mu.Unlock()
	l := *e.lines[id]
	l.Runs = slices.Clone(l.Runs)
	for i, r := range l.Runs {
		c := *r
		l.Runs[i] = &c
	}
	l.Notes = slices.Clone(l.Notes)
	return l
}

func (e *Engine) drive(ctx context.Context, d *driver, id, from string, rest int64) error {
	l := e.snapshot(id)
	t := &trip{e: e, d: d, id: id, steps: l.Spec.Active(), fails: map[string]int{}, picks: l.Picks}
	if len(t.steps) == 0 {
		return errors.New("this line has no steps")
	}
	if l.Work.Path == "" {
		w, note, err := prepare(ctx, e.dir+"/work", id, l.Spec)
		if err != nil {
			return cause(ctx, err)
		}
		e.append(id, "work.ready", w)
		if note != "" {
			e.append(id, "line.note", entered{Text: note})
		}
	}
	round, i := max(1, l.Round), 0
	for k, s := range t.steps {
		if s.ID == from {
			i = k
		}
	}
	// Going on from a step after a failed check: carry its problems along.
	if t.steps[i].Type == config.Work {
		for k := len(l.Runs) - 1; k >= 0 && l.Runs[k].Round == round; k-- {
			if r := l.Runs[k]; r.Step == t.steps[i].ID && r.Status == "done" {
				break
			} else if r.Verdict == "fail" {
				t.fix = append(t.fix, r.Problems...)
			}
		}
	}
	if len(l.Runs) > 0 {
		t.last = l.Runs[len(l.Runs)-1].Verdict
	}
	if rest > 0 {
		if err := t.rest(ctx, rest); err != nil {
			return err
		}
		round++
	}
	for {
		if i >= len(t.steps) {
			if l.Spec.RepeatMinutes == 0 {
				return nil
			}
			if err := t.rest(ctx, now()+int64(l.Spec.RepeatMinutes)*60000); err != nil {
				return err
			}
			round, i, t.last = round+1, 0, ""
			clear(t.fails)
			t.runs.Store(0)
		}
		st := t.steps[i]
		if st.When == "fail" && t.last != "fail" {
			i++
			continue
		}
		if err := ctx.Err(); err != nil {
			return context.Cause(ctx)
		}
		e.append(id, "step.entered", entered{Step: st.ID, Round: round})
		next, err := t.step(ctx, st)
		if err != nil {
			return cause(ctx, err)
		}
		if next == "" {
			i++
			continue
		}
		i = slices.IndexFunc(t.steps, func(s config.Step) bool { return s.ID == next })
		if i < 0 {
			i = 0
		}
	}
}

func cause(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return err
}

func (t *trip) rest(ctx context.Context, until int64) error {
	t.e.append(t.id, "line.resting", entered{NextAt: until})
	for {
		// Checked every few seconds so a computer that slept still wakes on time.
		left := time.Duration(until-now()) * time.Millisecond
		if left <= 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-time.After(min(left, 5*time.Second)):
		}
	}
}

func (t *trip) ask(ctx context.Context, a Ask) (answer, error) {
	a.ID = newID()
	ch := make(chan answer, 1)
	t.e.mu.Lock()
	t.d.answers[a.ID] = ch
	t.e.mu.Unlock()
	defer func() {
		t.e.mu.Lock()
		delete(t.d.answers, a.ID)
		t.e.mu.Unlock()
	}()
	t.e.append(t.id, "ask.opened", a)
	select {
	case <-ctx.Done():
		return answer{}, context.Cause(ctx)
	case v := <-ch:
		if a.Kind == "budget" && v.Choice == "raise" {
			v.Extra = max(1, t.e.snapshot(t.id).Spec.SpendLimit)
		}
		t.e.append(t.id, "ask.answered", v)
		return v, nil
	}
}

// step does one step and says where to go: "" for the next one, or a step id.
func (t *trip) step(ctx context.Context, st config.Step) (string, error) {
	switch st.Type {
	case config.You:
		return t.you(ctx, st)
	case config.Test:
		return t.test(ctx, st)
	}
	l := t.e.snapshot(t.id)
	ids := t.picks[st.ID]
	if len(ids) == 0 {
		return "", fmt.Errorf("no agent is ready for the step %q", st.Name)
	}
	pass := 1
	for _, r := range l.Runs {
		if r.Step == st.ID && r.Round == l.Round {
			pass = max(pass, r.Pass+1)
		}
	}
	fix, notes := t.fix, t.notes
	t.notes = nil
	if st.Type == config.Work {
		t.fix = nil
	}
	if st.Type == config.Work && st.Mode == "versions" && len(ids) > 1 {
		if l.Chosen == "" || !slices.Contains(ids, l.Chosen) {
			if err := t.versions(ctx, st, ids, pass, fix, notes); err != nil {
				return "", err
			}
			return t.after(ctx, st)
		}
		ids = []string{l.Chosen}
	}
	bad, problems := false, []string{}
	for n, id := range ids {
		say := notes
		if len(ids) > 1 && st.Type == config.Work {
			say = append(slices.Clone(notes), fmt.Sprintf("You are agent %d of %d on this step, working one after another in the same folder. Look at what is already there and do your share without undoing it.", n+1, len(ids)))
		}
		r, err := t.work(ctx, st, id, l.Work, pass, n, fix, say)
		if err != nil {
			return "", err
		}
		if st.Type == config.Review && r.Verdict == "fail" {
			bad, problems = true, append(problems, r.Problems...)
		}
	}
	if st.Type == config.Review {
		if next, err := t.judged(ctx, st, bad, problems); next != "" || err != nil {
			return next, err
		}
	}
	return t.after(ctx, st)
}

// judged decides what a check means. Failing never slips through: it goes
// back, or it comes to you.
func (t *trip) judged(ctx context.Context, st config.Step, bad bool, problems []string) (string, error) {
	t.last = "pass"
	if !bad {
		t.fails[st.ID] = 0
		return "", nil
	}
	t.last = "fail"
	if st.OnFail == "" {
		return "", nil // the next step decides, for example a You step
	}
	if t.fails[st.ID]++; t.fails[st.ID] <= st.MaxRetries {
		t.fix = problems
		return st.OnFail, nil
	}
	a, err := t.ask(ctx, Ask{Kind: "failing", Step: st.ID, Note: true, Text: fmt.Sprintf("%s still finds problems after %d tries. What now?", st.Name, t.fails[st.ID]), Detail: "- " + strings.Join(problems, "\n- "),
		Options: []Option{{"again", "Try again"}, {"accept", "Accept it anyway"}, {"stop", "Stop"}}})
	if err != nil {
		return "", err
	}
	t.fails[st.ID] = 0
	switch a.Choice {
	case "again":
		t.fix = problems
		if a.Said != "" {
			t.notes = []string{a.Said}
		}
		return st.OnFail, nil
	case "accept":
		return "", nil
	}
	return "", errStop
}

func (t *trip) after(ctx context.Context, st config.Step) (string, error) {
	if !st.AskAfter {
		return "", nil
	}
	l := t.e.snapshot(t.id)
	out := ""
	for _, r := range l.Runs {
		if r.Step == st.ID && r.Status == "done" {
			out = r.Output
		}
	}
	a, err := t.ask(ctx, Ask{Kind: "continue", Step: st.ID, Note: true, Text: st.Name + " is finished. Go on?", Detail: short(out, 8000),
		Options: []Option{{"go", "Go on"}, {"redo", "Do it again with my note"}, {"stop", "Stop"}}})
	if err != nil {
		return "", err
	}
	switch a.Choice {
	case "redo":
		if a.Said != "" {
			t.notes = []string{a.Said}
		}
		return st.ID, nil
	case "stop":
		return "", errStop
	}
	if a.Said != "" {
		t.e.append(t.id, "line.note", entered{Text: a.Said})
	}
	return "", nil
}

func (t *trip) versions(ctx context.Context, st config.Step, ids []string, pass int, fix, notes []string) error {
	w := t.e.snapshot(t.id).Work
	works, errs := make([]Work, len(ids)), make([]error, len(ids))
	for i := range ids {
		v, err := branchOff(ctx, w, i+1, newID())
		if err != nil {
			return err
		}
		works[i] = v
	}
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Go(func() { _, errs[i] = t.work(ctx, st, id, works[i], pass, i, fix, notes) })
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return err
	}
	var opts []Option
	var text strings.Builder
	for i, id := range ids {
		a, _ := t.e.agent(id)
		opts = append(opts, Option{id, a.Name})
		fmt.Fprintf(&text, "%s\n%s\n", a.Name, changes(ctx, works[i]))
	}
	a, err := t.ask(ctx, Ask{Kind: "version", Step: st.ID, Text: "Which version should go on?", Detail: text.String(), Options: opts})
	if err != nil {
		return err
	}
	i := slices.Index(ids, a.Choice)
	if _, err := git(ctx, w.Repo, "reset", "-q", "--hard", works[i].Branch); err != nil {
		return err
	}
	t.e.append(t.id, "version.chosen", entered{Text: a.Choice})
	return nil
}

// guard comes before every run and holds the line to its limits.
func (t *trip) guard(ctx context.Context, st config.Step, a config.Agent) (float64, error) {
	for {
		l := t.e.snapshot(t.id)
		maxRuns := t.e.Config().Settings.MaxRuns
		if int(t.runs.Load()) >= maxRuns {
			v, err := t.ask(ctx, Ask{Kind: "runs", Step: st.ID, Text: fmt.Sprintf("Agents have worked %d times on this line. Keep going?", t.runs.Load()), Options: []Option{{"go", "Keep going"}, {"stop", "Stop"}}})
			if err != nil {
				return 0, err
			}
			if v.Choice == "stop" {
				return 0, errStop
			}
			t.runs.Store(0)
		}
		if l.Spec.SpendLimit == 0 || a.Billing() != "metered" {
			return -1, nil
		}
		if left := l.Spec.SpendLimit + l.Extra - l.Spent; left > 0.001 {
			return left, nil
		}
		if err := t.raise(ctx, st, l); err != nil {
			return 0, err
		}
	}
}

func (t *trip) raise(ctx context.Context, st config.Step, l Line) error {
	v, err := t.ask(ctx, Ask{Kind: "budget", Step: st.ID, Text: fmt.Sprintf("This line reached its limit: $%.2f of $%.2f spent. Add another $%.2f?", l.Spent, l.Spec.SpendLimit+l.Extra, max(1, l.Spec.SpendLimit)),
		Options: []Option{{"raise", "Add it and go on"}, {"stop", "Stop"}}})
	if err != nil {
		return err
	}
	if v.Choice == "stop" {
		return errStop
	}
	return nil
}

// work has one agent do one step, and keeps asking you until that works out.
func (t *trip) work(ctx context.Context, st config.Step, id string, w Work, pass, n int, fix, notes []string) (Run, error) {
	for {
		a, err := t.e.agent(id)
		if err != nil {
			return Run{}, err
		}
		budget, err := t.guard(ctx, st, a)
		if err != nil {
			return Run{}, err
		}
		before, err := head(ctx, w.Repo)
		if err != nil {
			return Run{}, err
		}
		r, err := t.once(ctx, st, a, w, pass, n, budget, fix, notes)
		if ctx.Err() != nil {
			return r, context.Cause(ctx)
		}
		if st.Type == config.Review {
			if rerr := restore(ctx, w.Repo, before); rerr != nil {
				return r, rerr
			}
		} else if serr := save(ctx, w.Repo, st.Name+" by "+a.Name+": "+firstLine(t.e.snapshot(t.id).Spec.Objective)); serr != nil {
			return r, serr
		}
		if errors.Is(err, agent.ErrBudget) {
			if err := t.raise(ctx, st, t.e.snapshot(t.id)); err != nil {
				return r, err
			}
			continue
		}
		if err != nil {
			v, aerr := t.ask(ctx, Ask{Kind: "error", Step: st.ID, Note: true, Text: a.Name + " could not finish " + st.Name + ".", Detail: err.Error(), Options: []Option{{"again", "Try again"}, {"stop", "Stop"}}})
			if aerr != nil {
				return r, aerr
			}
			if v.Choice == "stop" {
				return r, errStop
			}
			if v.Said != "" {
				notes = append(slices.Clone(notes), v.Said)
			}
			continue
		}
		if st.Type == config.Review && r.Verdict == "" {
			v, aerr := t.ask(ctx, Ask{Kind: "unclear", Step: st.ID, Text: a.Name + " didn't say clearly whether this passes.", Detail: short(r.Output, 8000), Options: []Option{{"again", "Check again"}, {"pass", "It passes"}, {"fail", "It fails"}}})
			if aerr != nil {
				return r, aerr
			}
			if v.Choice == "again" {
				continue
			}
			if r.Verdict = v.Choice; r.Verdict == "fail" {
				r.Problems = []string{short(r.Output, 2000)}
			}
		}
		return r, nil
	}
}

// slot waits until another agent may work.
func (t *trip) slot(ctx context.Context) error {
	e := t.e
	stop := context.AfterFunc(ctx, func() { e.mu.Lock(); e.free.Broadcast(); e.mu.Unlock() })
	defer stop()
	e.mu.Lock()
	defer e.mu.Unlock()
	for e.busy >= e.cfg.Settings.MaxRunning && ctx.Err() == nil {
		e.free.Wait()
	}
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	e.busy++
	return nil
}

func (t *trip) once(ctx context.Context, st config.Step, a config.Agent, w Work, pass, n int, budget float64, fix, notes []string) (Run, error) {
	e, l := t.e, t.e.snapshot(t.id)
	r := Run{ID: newID(), Step: st.ID, Agent: a.ID, AgentName: a.Name, Billing: a.Billing(), Round: l.Round, Pass: pass, Version: n}
	if w.Repo != l.Work.Repo {
		r.Repo = w.Repo
	}
	e.append(t.id, "run.queued", r)
	if err := t.slot(ctx); err != nil {
		return r, err
	}
	t.runs.Add(1)
	defer func() { e.mu.Lock(); e.busy--; e.free.Broadcast(); e.mu.Unlock() }()

	minutes := a.MaxMinutes
	if minutes == 0 {
		minutes = e.Config().Settings.MaxMinutes
	}
	clock := newClock(time.Duration(minutes) * time.Minute)
	rctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go clock.watch(rctx, func() { cancel(errTime) })

	begin := time.Now()
	e.append(t.id, "run.started", runDelta{Run: r.ID})
	var mu sync.Mutex
	chars := 0
	flush := func() {
		mu.Lock()
		n := chars
		chars = 0
		mu.Unlock()
		if n > 0 {
			e.append(t.id, "run.activity", runDelta{Run: r.ID, Sec: int(time.Since(begin).Seconds()), N: n})
		}
	}
	beat, beatDone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(beatDone)
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
				flush()
			case <-beat:
				flush()
				return
			}
		}
	}()
	ask := prompt(&l, st, w.Path, fix, notes, changes(ctx, w))
	e.append(t.id, "run.prompt", runDelta{Run: r.ID, Text: ask})
	out, err := agent.Run(rctx, agent.Job{
		Agent: a, Key: e.keys.Get(a), Dir: w.Path, Budget: budget, Prompt: ask,
		Emit: func(ev agent.Event) {
			d := runDelta{Run: r.ID, Text: short(ev.Text, 60000), Full: ev.Full, In: ev.In, Out: ev.Out, Cost: ev.Cost, CostKnown: ev.CostKnown}
			if ev.Kind == "activity" {
				mu.Lock()
				chars += ev.N
				mu.Unlock()
				return
			}
			e.append(t.id, "run."+ev.Kind, d)
		},
		Ask: func(c context.Context, action, detail string) (bool, error) {
			key := a.ID + "\x00" + action
			e.mu.Lock()
			yes := t.d.always[key]
			e.mu.Unlock()
			if yes {
				return true, nil
			}
			clock.pause()
			defer clock.resume()
			v, err := t.ask(c, Ask{Kind: "permission", Step: st.ID, Text: a.Name + " wants to " + action + ".", Detail: detail,
				Options: []Option{{"yes", "Allow once"}, {"always", "Allow for this line"}, {"no", "Don't allow"}}})
			if v.Choice == "always" {
				e.mu.Lock()
				t.d.always[key] = true
				e.mu.Unlock()
			}
			return v.Choice == "yes" || v.Choice == "always", err
		},
	})
	close(beat)
	<-beatDone
	end := runEnd{Run: r.ID, Status: "done", Output: out}
	if err != nil {
		if end.Status, end.Error = "failed", err.Error(); ctx.Err() != nil {
			end.Status = "stopped"
		}
	} else if st.Type == config.Review {
		end.Verdict, end.Problems = verdict(out)
	}
	r.Output, r.Verdict, r.Problems = out, end.Verdict, end.Problems
	e.append(t.id, "run.finished", end)
	return r, err
}

// clock is a time limit that stands still while the agent waits for you.
type clock struct {
	mu     sync.Mutex
	left   time.Duration
	paused int
}

func newClock(d time.Duration) *clock { return &clock{left: d} }
func (c *clock) pause()               { c.mu.Lock(); c.paused++; c.mu.Unlock() }
func (c *clock) resume()              { c.mu.Lock(); c.paused--; c.mu.Unlock() }
func (c *clock) watch(ctx context.Context, out func()) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			c.mu.Lock()
			if c.paused == 0 {
				c.left -= time.Second
			}
			over := c.left <= 0
			c.mu.Unlock()
			if over {
				out()
				return
			}
		}
	}
}

// test runs your own command. Its exit code decides, not an opinion.
func (t *trip) test(ctx context.Context, st config.Step) (string, error) {
	e, l := t.e, t.e.snapshot(t.id)
	pass := 1
	for _, r := range l.Runs {
		if r.Step == st.ID && r.Round == l.Round {
			pass = r.Pass + 1
		}
	}
	r := Run{ID: newID(), Step: st.ID, AgentName: "Your command", Billing: "free", Round: l.Round, Pass: pass}
	e.append(t.id, "run.queued", r)
	if err := t.slot(ctx); err != nil {
		return "", err
	}
	defer func() { e.mu.Lock(); e.busy--; e.free.Broadcast(); e.mu.Unlock() }()
	e.append(t.id, "run.started", runDelta{Run: r.ID})
	e.append(t.id, "run.action", runDelta{Run: r.ID, Text: "Ran " + st.Command})
	before, err := head(ctx, l.Work.Repo)
	if err != nil {
		return "", err
	}
	limit, cancel := context.WithTimeoutCause(ctx, time.Duration(e.Config().Settings.MaxMinutes)*time.Minute, errTime)
	defer cancel()
	out, err := agent.Shell(limit, l.Work.Path, st.Command, func(agent.Event) {})
	if ctx.Err() != nil {
		return "", context.Cause(ctx)
	}
	if rerr := restore(ctx, l.Work.Repo, before); rerr != nil {
		return "", rerr
	}
	end := runEnd{Run: r.ID, Status: "done", Verdict: "pass"}
	if len(out) > 20000 {
		out = "[the start was cut]\n" + out[len(out)-20000:]
	}
	if end.Output = strings.ToValidUTF8(out, "?"); err != nil {
		end.Verdict, end.Problems = "fail", []string{"The command `" + st.Command + "` failed (" + err.Error() + "). Its output ended with:\n" + end.Output[max(0, len(end.Output)-6000):]}
	} else if strings.TrimSpace(out) == "" {
		end.Output = "Passed, no output."
	}
	e.append(t.id, "run.finished", end)
	if next, err := t.judged(ctx, st, end.Verdict == "fail", end.Problems); next != "" || err != nil {
		return next, err
	}
	return t.after(ctx, st)
}

func (t *trip) you(ctx context.Context, st config.Step) (string, error) {
	l := t.e.snapshot(t.id)
	if l.Spec.RepeatMinutes > 0 {
		detail := ""
		for _, r := range l.Runs {
			if r.Round == l.Round && r.Verdict == "fail" {
				detail = "- " + strings.Join(r.Problems, "\n- ")
			}
		}
		text := "Something changed."
		if st.When != "fail" {
			text = "This round is finished."
		}
		a, err := t.ask(ctx, Ask{Kind: "changed", Step: st.ID, Text: text, Detail: detail, Note: true, Options: []Option{{"go", "OK, keep watching"}, {"stop", "Stop watching"}}})
		if err != nil {
			return "", err
		}
		if a.Choice == "stop" {
			return "", errStop
		}
		if a.Said != "" {
			t.e.append(t.id, "line.note", entered{Text: a.Said})
		}
		return "", nil
	}
	changed := strings.TrimSpace(changes(ctx, l.Work))
	text := "The work is finished, but nobody double-checked it. Is this what you wanted?"
	if t.last == "pass" {
		text = "The work passed its checks. Is this what you wanted?"
	} else if t.last == "fail" {
		text = "The last check found problems. What do you want to do?"
	}
	problem := ""
	for {
		opts := []Option{{"keep", "Accept"}}
		if changed != "" && l.Work.Source != "" {
			opts = []Option{{"apply", "Accept and update my folder"}, {"keep", "Accept, keep separate"}}
		}
		opts = append(opts, Option{"back", "Send back with my note"}, Option{"stop", "Stop"})
		detail := problem
		for i := len(l.Runs) - 1; i >= 0 && detail == ""; i-- {
			if r := l.Runs[i]; r.Status == "done" && r.Verdict == "" && r.Agent != "" {
				detail = short(r.Output, 8000)
			}
		}
		a, err := t.ask(ctx, Ask{Kind: "final", Step: st.ID, Text: text, Detail: detail, Note: true, Options: opts})
		if err != nil {
			return "", err
		}
		switch a.Choice {
		case "apply":
			if err := deliver(ctx, l.Work, l.Spec.Objective); err != nil {
				text, problem = "Your folder was not updated.", err.Error()
				continue
			}
			t.e.append(t.id, "line.applied", entered{Text: l.Work.Source})
			if l.Work.Kind == "copy" { // your folder now matches, so later changes count from here
				if h, err := head(ctx, l.Work.Repo); err == nil {
					l.Work.Base = h
					t.e.append(t.id, "work.ready", l.Work)
				}
			}
			return "", nil
		case "back":
			for _, s := range t.steps {
				if s.Main {
					if t.notes = []string{a.Said}; a.Said == "" {
						t.notes = []string{"The person was not satisfied with the last result. Improve it."}
					}
					clear(t.fails)
					return s.ID, nil
				}
			}
			return t.steps[0].ID, nil
		case "stop":
			return "", errStop
		}
		return "", nil
	}
}
