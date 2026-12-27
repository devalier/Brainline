package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// runPractice is a stand-in that costs nothing. As a checker it finds one
// problem on the first look and passes the second, so you can see the loop.
func runPractice(ctx context.Context, j Job) (string, error) {
	tick := 90 * time.Millisecond
	if j.Agent.Model == "fast" {
		tick = time.Millisecond
	}
	pause := func(n int) error {
		for i := range n {
			select {
			case <-ctx.Done():
				return context.Cause(ctx)
			case <-time.After(tick):
				j.Emit(Event{Kind: "activity", N: 40 + (i*i*37)%400})
			}
		}
		return nil
	}
	j.Emit(Event{Kind: "action", Text: "Read the objective"})
	if err := pause(40); err != nil {
		return "", err
	}
	j.Emit(Event{Kind: "reasoning", Text: "This is a practice run. I only pretend to think, and I write one small file.", Full: true})
	j.Emit(Event{Kind: "usage", In: 1200, Out: 300, CostKnown: true})
	review, again := strings.Contains(j.Prompt, `"verdict"`), strings.Contains(j.Prompt, "PROBLEMS TO FIX") || strings.Contains(j.Prompt, "EARLIER PROBLEMS")
	file := filepath.Join(j.Dir, "practice.md")
	if review {
		j.Emit(Event{Kind: "action", Text: "Read practice.md"})
		if err := pause(30); err != nil {
			return "", err
		}
		if !again {
			return "I found one problem.\n```json\n{\"verdict\":\"fail\",\"problems\":[\"practice.md doesn't say which agent wrote it\"]}\n```", nil
		}
		return "The problem is fixed.\n```json\n{\"verdict\":\"pass\",\"problems\":[]}\n```", nil
	}
	if strings.Contains(j.Prompt, "Do not do the work yet") {
		if err := pause(20); err != nil {
			return "", err
		}
		return "1. Write practice.md.\n2. Check that it exists.", nil
	}
	if j.Agent.Edit == "ask" {
		ok, err := j.Ask(ctx, "change a file", "practice.md")
		if err != nil {
			return "", err
		}
		if !ok {
			return "I was not allowed to write the file, so nothing changed.", nil
		}
	}
	text := "# Practice\n\nThis file was written by a practice run.\n"
	if again {
		text += fmt.Sprintf("\nWritten by %s.\n", j.Agent.Name)
	}
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		return "", err
	}
	j.Emit(Event{Kind: "action", Text: "Wrote practice.md"})
	if err := pause(50); err != nil {
		return "", err
	}
	return "I wrote practice.md.", nil
}
