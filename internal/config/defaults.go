package config

import "runtime"

// Default is only a starting point. Every value here can be edited on screen.
func Default() *Config {
	sandbox := "sandbox"
	if runtime.GOOS == "windows" {
		sandbox = "deny" // Claude Code has no command sandbox on Windows itself
	}
	all := []string{"plan", "build", "check", "research", "create", "analyse", "write", "operate", "watch"}
	return &Config{
		Version:  1,
		Settings: Settings{MaxRunning: 4, Pick: "fit", SpendLimit: 5, MaxMinutes: 30, MaxRuns: 30},
		Agents: []Agent{
			{ID: "claude-code", Name: "Claude Code", Company: "Anthropic", Type: Claude, Command: "claude", GoodAt: all, Fit: 5, Edit: "allow", Run: sandbox, Net: "allow", Enabled: true},
			{ID: "codex", Name: "Codex", Company: "OpenAI", Type: Codex, Command: "codex", GoodAt: all, Fit: 4, Edit: "allow", Run: "sandbox", Net: "allow", Enabled: true},
			{ID: "antigravity", Name: "Antigravity", Company: "Google", Type: Antigravity, Command: "agy", GoodAt: all, Fit: 4, Edit: "allow", Run: "sandbox", Net: "allow", Enabled: true},
		},
		Kinds: []Kind{
			{ID: "build", Name: "Build", Color: "blue", Done: "It runs, and the tests pass.", DoubleCheck: true,
				Words: []string{"build", "fix", "app", "code", "release", "deploy", "website", "bug", "feature", "api"},
				Steps: steps("Build", "build", "Make the change described in the plan. Add or update tests. Say how you tested it.", true)},
			{ID: "create", Name: "Create", Color: "rose", Done: "You pick a version you like.",
				Words: []string{"image", "picture", "poster", "logo", "write", "story", "post", "design", "draw", "campaign", "article"},
				Steps: steps("Create", "create", "Make the piece described in the plan. Save it as files in this folder.", false)},
			{ID: "research", Name: "Research", Color: "gold", Done: "Every claim has a source that supports it.", DoubleCheck: true,
				Words: []string{"research", "find out", "whether", "learn", "compare", "sources", "evidence"},
				Steps: steps("Research", "research", "Answer the question. Save a report as report.md. For every claim give the source, its address and an exact quote. Say plainly what you could not find out.", false)},
			{ID: "analyse", Name: "Analyse", Color: "teal", Done: "The figures come out the same when recalculated.", DoubleCheck: true,
				Words: []string{"why", "data", "numbers", "sales", "cost", "trend", "forecast", "spreadsheet", "analyse", "analyze"},
				Steps: steps("Analyse", "analyse", "Answer the question from the data. Save the answer as report.md and keep the calculation as a script that can be run again.", false)},
			{ID: "operate", Name: "Operate", Color: "orange", Done: "The other system confirms each action.",
				Words: []string{"inbox", "email", "book", "send", "schedule", "order", "invoice", "pay", "reply"},
				Steps: []Step{plan(true), {ID: "main", Name: "Do it", Type: Work, Skill: "operate", Main: true, Instructions: "Carry out the approved plan and nothing more. List each action and the confirmation you received."}, you()}},
			{ID: "watch", Name: "Watch", Color: "violet", Done: "Never finishes. It tells you when something changes.", RepeatMinutes: 60,
				Words: []string{"tell me when", "watch", "monitor", "alert", "track", "keep an eye"},
				Steps: []Step{
					{ID: "main", Name: "Look", Type: Review, Skill: "watch", Main: true, Instructions: "Look at the thing described in the objective and record its current state. Compare it with your last look, if there is one. Verdict pass means nothing important changed. Verdict fail means something changed: list each change as a problem."},
					{ID: "you", Name: "You", Type: You, When: "fail"}}},
		},
	}
}

func plan(ask bool) Step {
	return Step{ID: "plan", Name: "Plan", Type: Work, Skill: "plan", Lead: true, AskAfter: ask, Instructions: "Read the objective and look at what is already here. Write a short plan: the parts, the order, and how each part will be tested. Do not do the work yet."}
}
func you() Step { return Step{ID: "you", Name: "You", Type: You} }

func steps(name, skill, say string, test bool) []Step {
	s := []Step{plan(false), {ID: "main", Name: name, Type: Work, Skill: skill, Main: true, Instructions: say}}
	if test {
		s = append(s, Step{ID: "test", Name: "Test", Type: Test, OnFail: "main", MaxRetries: 3})
	}
	return append(s,
		Step{ID: "challenge", Name: "Challenge", Type: Review, Skill: "check", DoubleCheck: true, OnFail: "main", MaxRetries: 2, Instructions: "Try to prove this work wrong. Check it yourself instead of trusting what was reported. Fail it only for real problems, and say exactly how to see each one."},
		Step{ID: "judge", Name: "Judge", Type: Review, Skill: "check", DoubleCheck: true, OnFail: "main", MaxRetries: 1, Instructions: "Weigh the work against the objective and the challenge. Pass it only if the objective is met and proven."},
		you())
}
