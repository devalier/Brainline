// Package engine moves work from step to step. It is ordinary code: no model
// decides what happens next, what counts as passed, or what may be spent.
package engine

import (
	"encoding/json"
	"slices"

	"github.com/devalier/brainline/internal/config"
	"github.com/devalier/brainline/internal/store"
)

// Spec is what you set up for one line.
type Spec struct {
	Objective     string        `json:"objective"`
	KindID        string        `json:"kindId"`
	KindName      string        `json:"kindName"`
	Color         string        `json:"color"`
	Done          string        `json:"done"`
	Folder        string        `json:"folder"`
	DoubleCheck   bool          `json:"doubleCheck"`
	Pick          string        `json:"pick"`
	SpendLimit    float64       `json:"spendLimit"`
	RepeatMinutes int           `json:"repeatMinutes"`
	Steps         []config.Step `json:"steps"`
}

type Option struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// Ask is something only you can decide.
type Ask struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Step     string   `json:"step"`
	Text     string   `json:"text"`
	Detail   string   `json:"detail"`
	Options  []Option `json:"options"`
	Note     bool     `json:"note"` // a written note is welcome
	Opened   int64    `json:"opened"`
	Answered int64    `json:"answered"`
	Choice   string   `json:"choice"`
	Said     string   `json:"said"`
}

// Run is one agent doing one step once.
type Run struct {
	ID        string   `json:"id"`
	Step      string   `json:"step"`
	Agent     string   `json:"agent"`
	AgentName string   `json:"agentName"`
	Billing   string   `json:"billing"`
	Round     int      `json:"round"`
	Pass      int      `json:"pass"`
	Repo      string   `json:"repo"` // its own copy, when versions are compared
	Version   int      `json:"version"`
	Queued    int64    `json:"queued"`
	Started   int64    `json:"started"`
	Ended     int64    `json:"ended"`
	Status    string   `json:"status"` // queued, working, done, failed, stopped
	Verdict   string   `json:"verdict"`
	Problems  []string `json:"problems"`
	Output    string   `json:"output"`
	Error     string   `json:"error"`
	Last      string   `json:"last"` // the latest action
	Actions   int      `json:"actions"`
	Reasoning string   `json:"reasoning"` // full, summary or empty
	In        int64    `json:"in"`
	Out       int64    `json:"out"`
	Cost      float64  `json:"cost"`
	CostKnown bool     `json:"costKnown"`
	PlanUse   string   `json:"planUse"`
	Activity  [][2]int `json:"activity"` // second, characters
}

type Work struct {
	Kind   string `json:"kind"` // project (a git repository), copy or new
	Path   string `json:"path"` // where the agents work
	Repo   string `json:"repo"`
	Sub    string `json:"sub"`
	Source string `json:"source"`
	Branch string `json:"branch"`
	Base   string `json:"base"`
}

type Line struct {
	ID       string              `json:"id"`
	Seq      int64               `json:"seq"`
	Created  int64               `json:"created"`
	Started  int64               `json:"started"`
	Ended    int64               `json:"ended"`
	Status   string              `json:"status"` // draft, running, resting, stopped, done
	Reason   string              `json:"reason"`
	Archived bool                `json:"archived"`
	Spec     Spec                `json:"spec"`
	Picks    map[string][]string `json:"picks"`
	Why      map[string]string   `json:"why"`
	At       string              `json:"at"`
	Round    int                 `json:"round"`
	NextAt   int64               `json:"nextAt"`
	Work     Work                `json:"work"`
	Chosen   string              `json:"chosen"` // the version you picked
	Runs     []*Run              `json:"runs"`
	Asks     []*Ask              `json:"asks"`
	Notes    []string            `json:"notes"`
	Spent    float64             `json:"spent"`
	Extra    float64             `json:"extra"` // added to the spending limit by you
}

func (l *Line) run(id string) *Run {
	for i := len(l.Runs) - 1; i >= 0; i-- {
		if l.Runs[i].ID == id {
			return l.Runs[i]
		}
	}
	return &Run{}
}

// Steps returns the steps that will really run.
func (s Spec) Active() []config.Step {
	return slices.DeleteFunc(slices.Clone(s.Steps), func(x config.Step) bool {
		return x.DoubleCheck && !s.DoubleCheck || x.Type == config.Test && x.Command == ""
	})
}

// Event payloads.
type runDelta struct {
	Run       string  `json:"run"`
	Text      string  `json:"text,omitempty"`
	Full      bool    `json:"full,omitempty"`
	Sec       int     `json:"sec,omitempty"`
	N         int     `json:"n,omitempty"`
	In        int64   `json:"in,omitempty"`
	Out       int64   `json:"out,omitempty"`
	Cost      float64 `json:"cost,omitempty"`
	CostKnown bool    `json:"costKnown,omitempty"`
}
type runEnd struct {
	Run      string   `json:"run"`
	Status   string   `json:"status"`
	Output   string   `json:"output"`
	Error    string   `json:"error"`
	Verdict  string   `json:"verdict"`
	Problems []string `json:"problems"`
}
type started struct {
	Spec  Spec                `json:"spec"`
	Picks map[string][]string `json:"picks"`
	Why   map[string]string   `json:"why"`
}
type answer struct {
	ID     string  `json:"id"`
	Choice string  `json:"choice"`
	Said   string  `json:"said"`
	Extra  float64 `json:"extra"`
}
type entered struct {
	Step   string `json:"step"`
	Round  int    `json:"round"`
	NextAt int64  `json:"nextAt"`
	Text   string `json:"text"`
}

func read[T any](e store.Event) T {
	var v T
	_ = json.Unmarshal(e.Data, &v)
	return v
}

// apply is the only place a line changes. Replaying the log gives the same line.
func apply(l *Line, e store.Event) {
	l.Seq = e.Seq
	switch e.Type {
	case "line.created":
		*l = Line{ID: e.Line, Seq: e.Seq, Created: e.TS, Status: "draft", Spec: read[Spec](e), Runs: []*Run{}, Asks: []*Ask{}, Notes: []string{}}
	case "line.edited":
		l.Spec = read[Spec](e)
	case "line.started":
		s := read[started](e)
		l.Spec, l.Picks, l.Why = s.Spec, s.Picks, s.Why
		if l.Started == 0 {
			l.Started = e.TS
		}
		l.Status, l.Reason, l.Ended = "running", "", 0
	case "work.ready":
		l.Work = read[Work](e)
	case "step.entered":
		s := read[entered](e)
		if s.Round != l.Round {
			l.Chosen = ""
		}
		l.At, l.Round, l.Status, l.NextAt = s.Step, s.Round, "running", 0
	case "line.resting":
		l.Status, l.NextAt = "resting", read[entered](e).NextAt
	case "line.stopped", "line.done":
		l.Status, l.Reason, l.Ended, l.NextAt = e.Type[5:], read[entered](e).Text, e.TS, 0
		for _, a := range l.Asks {
			if a.Answered == 0 {
				a.Answered, a.Choice = e.TS, "closed"
			}
		}
		for _, r := range l.Runs {
			if r.Ended == 0 {
				r.Ended, r.Status = e.TS, "stopped"
			}
		}
	case "line.archived":
		l.Archived = true
	case "line.restored":
		l.Archived = false
	case "line.note":
		l.Notes = append(l.Notes, read[entered](e).Text)
	case "version.chosen":
		l.Chosen = read[entered](e).Text
	case "run.queued":
		r := read[Run](e)
		r.Queued, r.Status = e.TS, "queued"
		r.Problems, r.Activity = []string{}, [][2]int{}
		l.Runs = append(l.Runs, &r)
	case "run.started":
		r := l.run(read[runDelta](e).Run)
		r.Started, r.Status = e.TS, "working"
	case "run.action":
		d := read[runDelta](e)
		r := l.run(d.Run)
		r.Last = d.Text
		r.Actions++
	case "run.reasoning":
		d := read[runDelta](e)
		if r := l.run(d.Run); d.Full {
			r.Reasoning = "full"
		} else {
			r.Reasoning = "summary"
		}
	case "run.activity":
		d := read[runDelta](e)
		r := l.run(d.Run)
		r.Activity = append(r.Activity, [2]int{d.Sec, d.N})
	case "run.plan":
		d := read[runDelta](e)
		l.run(d.Run).PlanUse = d.Text
	case "run.usage":
		d := read[runDelta](e)
		r := l.run(d.Run)
		r.In, r.Out, r.Cost = r.In+d.In, r.Out+d.Out, r.Cost+d.Cost
		r.CostKnown = d.CostKnown
		l.Spent += d.Cost
	case "run.finished":
		d := read[runEnd](e)
		r := l.run(d.Run)
		r.Ended, r.Status, r.Output, r.Error, r.Verdict = e.TS, d.Status, d.Output, d.Error, d.Verdict
		if r.Problems = d.Problems; r.Problems == nil {
			r.Problems = []string{}
		}
	case "ask.opened":
		a := read[Ask](e)
		a.Opened = e.TS
		l.Asks = append(l.Asks, &a)
	case "ask.answered":
		d := read[answer](e)
		for _, a := range l.Asks {
			if a.ID == d.ID {
				a.Answered, a.Choice, a.Said = e.TS, d.Choice, d.Said
			}
		}
		l.Extra += d.Extra
	}
}

// Replay rebuilds a line from its events.
func Replay(events []store.Event) *Line {
	l := &Line{}
	for _, e := range events {
		apply(l, e)
	}
	return l
}
