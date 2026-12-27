// Package agent starts one agent on one piece of work and reports what it does.
package agent

import (
	"context"
	"errors"

	"github.com/devalier/brainline/internal/config"
)

// Event is something an agent did. Kind is action, reasoning, text, activity,
// usage, plan (how much of a subscription is used) or notice.
type Event struct {
	Kind      string
	Text      string
	Full      bool // reasoning is the full text, not a summary
	N         int  // activity: characters produced
	In, Out   int64
	Cost      float64
	CostKnown bool
}

type Job struct {
	Agent  config.Agent
	Key    string
	Prompt string
	Dir    string
	// Budget is what may still be spent, in dollars. Negative means no limit.
	Budget float64
	Emit   func(Event)
	// Ask puts a permission question to the person and waits.
	Ask func(ctx context.Context, action, detail string) (bool, error)
}

var ErrBudget = errors.New("the spending limit was reached")

// Run does the job and returns the agent's final answer.
func Run(ctx context.Context, j Job) (string, error) {
	switch j.Agent.Type {
	case config.OpenAI:
		return runOpenAI(ctx, j)
	case config.Anthropic:
		return runAnthropic(ctx, j)
	case config.Practice:
		return runPractice(ctx, j)
	}
	return runApp(ctx, j)
}

func price(a config.Agent, in, out int64) (float64, bool) {
	if a.Billing() == "free" {
		return 0, true
	}
	return (float64(in)*a.PriceIn + float64(out)*a.PriceOut) / 1e6, a.PriceIn > 0 || a.PriceOut > 0
}

// maxTokens keeps one reply within what is left of the budget.
func maxTokens(j Job, spent float64, want int64) (int64, error) {
	if j.Budget < 0 || j.Agent.PriceOut <= 0 || j.Agent.Billing() != "metered" {
		return want, nil
	}
	left := int64((j.Budget - spent) / j.Agent.PriceOut * 1e6)
	if left < 256 {
		return 0, ErrBudget
	}
	return min(want, left), nil
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && s[cut]&0xC0 == 0x80 {
		cut--
	}
	return s[:cut] + "\n[the rest was cut]"
}
