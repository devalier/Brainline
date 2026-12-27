package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/devalier/brainline/internal/config"
)

func stand(id, company string, fit int) config.Agent {
	return config.Agent{ID: id, Name: strings.ToUpper(id), Company: company, Type: config.Practice, Model: "fast", Fit: fit, Edit: "allow", Enabled: true,
		GoodAt: []string{"plan", "build", "check", "create", "watch", "operate"}}
}

func open(t *testing.T, dir string, change func(*config.Config)) *Engine {
	t.Helper()
	if _, err := os.Stat(filepath.Join(dir, "config.json")); err != nil {
		c := config.Default()
		c.Agents = []config.Agent{stand("a", "One", 5), stand("b", "Two", 4), stand("c", "Three", 3)}
		if change != nil {
			change(c)
		}
		if err := c.Validate(); err != nil {
			t.Fatal(err)
		}
		if err := config.Save(filepath.Join(dir, "config.json"), c, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	e, err := Open(dir, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func until(t *testing.T, e *Engine, id string, what string, ok func(*Line) bool) *Line {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if l := e.View(id); ok(l) {
			return l
		}
	}
	b, _ := json.MarshalIndent(e.View(id), "", " ")
	t.Fatalf("never happened: %s\n%s", what, b)
	return nil
}

func open1(l *Line) *Ask {
	for _, a := range l.Asks {
		if a.Answered == 0 {
			return a
		}
	}
	return nil
}
func asks(kind string) func(*Line) bool {
	return func(l *Line) bool { a := open1(l); return a != nil && a.Kind == kind }
}
func is(status string) func(*Line) bool { return func(l *Line) bool { return l.Status == status } }

func answerIt(t *testing.T, e *Engine, l *Line, choice, note string) {
	t.Helper()
	if err := e.Answer(l.ID, open1(l).ID, choice, note); err != nil {
		t.Fatal(err)
	}
}
func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
func sh(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command(args[0], args[1:]...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	b, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", args, b)
	}
	return string(b)
}
func steps(l *Line) (out []string) {
	for _, r := range l.Runs {
		out = append(out, r.Step+":"+r.Agent+":"+r.Verdict)
	}
	return
}

func TestDoubleCheckSendsWorkBackAndProjectIsSafe(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	sh(t, repo, "git", "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("hi\n"), 0o644)
	sh(t, repo, "git", "add", ".")
	sh(t, repo, "git", "commit", "-qm", "first")
	e := open(t, t.TempDir(), nil)
	defer e.Close()
	id := must(e.Create("Build a thing", "build", repo))
	if err := e.Start(id, "", ""); err != nil {
		t.Fatal(err)
	}
	l := until(t, e, id, "final question", asks("final"))
	want := []string{"plan:a:", "main:a:", "challenge:b:fail", "main:a:", "challenge:b:pass", "judge:c:pass"}
	if !reflect.DeepEqual(steps(l), want) {
		t.Fatalf("steps were %v", steps(l))
	}
	if _, err := os.Stat(filepath.Join(repo, "practice.md")); err == nil {
		t.Fatal("the project changed before it was accepted")
	}
	// A project with unsaved changes must not be touched.
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("mine\n"), 0o644)
	answerIt(t, e, l, "apply", "")
	l = until(t, e, id, "refusal", func(l *Line) bool { a := open1(l); return a != nil && strings.Contains(a.Detail, "aren't committed") })
	sh(t, repo, "git", "checkout", "a.txt")
	answerIt(t, e, l, "apply", "")
	l = until(t, e, id, "done", is("done"))
	if b, _ := os.ReadFile(filepath.Join(repo, "practice.md")); !strings.Contains(string(b), "Written by A") {
		t.Fatalf("the accepted file is %q", b)
	}
	// The log alone must rebuild the same line.
	again := must(e.At(id, 0))
	again.Why, l.Why = nil, nil
	x, _ := json.Marshal(again)
	y, _ := json.Marshal(l)
	if string(x) != string(y) {
		t.Fatalf("replay differs:\n%s\n%s", x, y)
	}
}

func TestPlainFolderIsCopiedAndConflictsAreRefused(t *testing.T) {
	t.Parallel()
	src := t.TempDir()
	e := open(t, t.TempDir(), nil)
	defer e.Close()
	id := must(e.Create("Make a poster", "create", src))
	e.Start(id, "", "")
	l := until(t, e, id, "final question", asks("final"))
	mine := filepath.Join(src, "practice.md")
	os.WriteFile(mine, []byte("mine"), 0o644)
	answerIt(t, e, l, "apply", "")
	l = until(t, e, id, "refusal", func(l *Line) bool { a := open1(l); return a != nil && strings.Contains(a.Detail, "nothing was copied") })
	if b, _ := os.ReadFile(mine); string(b) != "mine" {
		t.Fatal("overwrote a file")
	}
	os.Remove(mine)
	answerIt(t, e, l, "back", "Say who wrote it")
	l = until(t, e, id, "second try", func(l *Line) bool { return asks("final")(l) && len(l.Runs) == 3 })
	answerIt(t, e, l, "apply", "")
	until(t, e, id, "done", is("done"))
	if _, err := os.Stat(mine); err != nil {
		t.Fatal("the result was not copied back")
	}
}

func TestTwoVersionsAndSlots(t *testing.T) {
	t.Parallel()
	e := open(t, t.TempDir(), func(c *config.Config) { c.Settings.MaxRunning = 1 })
	defer e.Close()
	id := must(e.Create("Draw", "create", ""))
	s := e.View(id).Spec
	s.Steps[1].Mode = "versions"
	if err := e.Edit(id, s); err != nil {
		t.Fatal(err)
	}
	e.Start(id, "", "")
	l := until(t, e, id, "choice", asks("version"))
	if len(l.Runs) != 3 || l.Runs[1].Agent == l.Runs[2].Agent {
		t.Fatalf("runs were %v", steps(l))
	}
	first, second := l.Runs[1], l.Runs[2]
	if first.Started > second.Started {
		first, second = second, first
	}
	if second.Started < first.Ended {
		t.Fatal("two agents worked at once, but the limit is one")
	}
	for _, r := range l.Runs[1:] { // each version can be opened before choosing
		if b := must(e.File(context.Background(), id, r.ID, "practice.md")); !strings.Contains(string(b), "practice run") {
			t.Fatalf("version of %s shows %q", r.AgentName, b)
		}
	}
	answerIt(t, e, l, "b", "")
	l = until(t, e, id, "final", asks("final"))
	if l.Chosen != "b" {
		t.Fatal("the choice was lost")
	}
}

func TestYourTestCommandDecides(t *testing.T) {
	t.Parallel()
	e := open(t, t.TempDir(), nil)
	defer e.Close()
	id := must(e.Create("Build", "build", ""))
	s := e.View(id).Spec
	s.DoubleCheck = false
	s.Steps[2].Command = "echo junk > junk.txt; grep 'Written by' practice.md"
	e.Edit(id, s)
	e.Start(id, "", "")
	l := until(t, e, id, "final", asks("final"))
	if got := steps(l); !reflect.DeepEqual(got, []string{"plan:a:", "main:a:", "test::fail", "main:a:", "test::pass"}) {
		t.Fatalf("steps were %v", got)
	}
	f := must(e.Files(context.Background(), id, ""))
	if len(f) != 1 || f[0].Name != "practice.md" {
		t.Fatalf("a check left files behind: %v", f)
	}
}

func TestStopContinueAndRestart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	slow := func(c *config.Config) { c.Agents[0].Model = "" }
	e := open(t, dir, slow)
	id := must(e.Create("Make", "create", ""))
	e.Start(id, "", "")
	until(t, e, id, "work", func(l *Line) bool { return len(l.Runs) > 0 && l.Runs[0].Status == "working" })
	if err := e.Stop(id); err != nil {
		t.Fatal(err)
	}
	l := e.View(id)
	if l.Status != "stopped" || l.Runs[0].Status != "stopped" {
		t.Fatalf("status %s, run %s", l.Status, l.Runs[0].Status)
	}
	if err := e.Start(id, "main", "Use blue"); err != nil {
		t.Fatal(err)
	}
	until(t, e, id, "main", func(l *Line) bool {
		return l.Runs[len(l.Runs)-1].Step == "main" && l.Runs[len(l.Runs)-1].Status == "working"
	})
	e.Close() // closing in the middle of work
	e = open(t, dir, nil)
	l = e.View(id)
	if l.Status != "stopped" || !strings.Contains(l.Reason, "closed") || l.Notes[0] != "Use blue" {
		t.Fatalf("after reopening: %s, %s, %v", l.Status, l.Reason, l.Notes)
	}
	c := e.Config()
	c.Agents[0].Model = "fast"
	if err := e.SetConfig(c); err != nil {
		t.Fatal(err)
	}
	e.CheckAgents(context.Background())
	if err := e.Start(id, "", ""); err != nil {
		t.Fatal(err)
	}
	until(t, e, id, "final", asks("final"))
	e.Close() // closing while it waits for you
	e = open(t, dir, nil)
	defer e.Close()
	l = until(t, e, id, "the question again", asks("final"))
	answerIt(t, e, l, "keep", "")
	until(t, e, id, "done", is("done"))
}

func TestRepeatedFailureComesToYou(t *testing.T) {
	t.Parallel()
	e := open(t, t.TempDir(), nil)
	defer e.Close()
	id := must(e.Create("Build", "build", ""))
	s := e.View(id).Spec
	s.DoubleCheck = false
	s.Steps[2].Command, s.Steps[2].MaxRetries = "exit 3", 1
	e.Edit(id, s)
	e.Start(id, "", "")
	l := until(t, e, id, "failing", asks("failing"))
	answerIt(t, e, l, "accept", "")
	l = until(t, e, id, "final", asks("final"))
	if !strings.Contains(open1(l).Text, "found problems") {
		t.Fatal("the final question hides the failed check")
	}
}

func TestPickRules(t *testing.T) {
	t.Parallel()
	c := config.Default()
	c.Agents = []config.Agent{stand("a", "One", 5), stand("a2", "One", 5), stand("b", "Two", 2), stand("off", "Four", 5)}
	c.Agents[3].Enabled = false
	s := Spec{Pick: "fit", DoubleCheck: true, Steps: slices.Clone(c.Kinds[0].Steps)}
	p, _ := Pick(s, c, func(string) bool { return true })
	if p["main"][0] != "a" || p["challenge"][0] != "b" || p["judge"][0] != "b" {
		t.Fatalf("picks were %v", p)
	}
	s.Steps[1].Agents = []string{"b", "off"}
	p, _ = Pick(s, c, func(string) bool { return true })
	if !reflect.DeepEqual(p["main"], []string{"b", "off"}) || p["challenge"][0] != "a" {
		t.Fatalf("your choice was changed: %v", p)
	}
}

func TestVerdict(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"ok {\"verdict\":\"pass\",\"problems\":[]}": "pass", "```json\n{\"verdict\": \"FAIL\", \"problems\": [\"x\"]}\n```": "fail",
		"I think it is fine": "", "Verdict: fail": "fail", "{\"verdict\":\"maybe\"}": "", "say pass or fail": "", "": "",
		"{\"verdict\":\"pass or fail\",\"problems\":[]}": "",
	} {
		if got, _ := verdict(in); got != want {
			t.Errorf("%q gave %q, want %q", in, got, want)
		}
	}
}

// A small OpenAI-style service that asks for a tool, then answers.
func fakeAPI(t *testing.T, calls *atomic.Int32) *httptest.Server {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"error":{"message":"bad key"}}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/models") {
			fmt.Fprint(w, `{"data":[{"id":"m1"}]}`)
			return
		}
		var b struct {
			Messages []struct{ Role, Content string }
		}
		json.NewDecoder(r.Body).Decode(&b)
		calls.Add(1)
		say := func(s string) { fmt.Fprintf(w, "data: %s\n\n", s) }
		if last := b.Messages[len(b.Messages)-1]; last.Role == "tool" {
			c, _ := json.Marshal("The command said: " + last.Content)
			say(`{"choices":[{"delta":{"content":` + string(c) + `}}]}`)
			say(`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":100000,"completion_tokens":100000}}`)
		} else {
			say(`{"choices":[{"delta":{"reasoning_content":"I should run it.","tool_calls":[{"index":0,"id":"c1","function":{"name":"run_command","arguments":"{\"comm"}}]}}]}`)
			say(`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"and\":\"echo hello > out.txt; cat out.txt\"}"}}]},"finish_reason":"tool_calls"}]}`)
		}
		say("[DONE]")
	}))
	t.Cleanup(s.Close)
	return s
}

func TestAPIAgentPermissionAndBudget(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	api := fakeAPI(t, &calls)
	e := open(t, t.TempDir(), func(c *config.Config) {
		c.Agents = []config.Agent{{ID: "api", Name: "Api", Company: "X", Type: config.OpenAI, BaseURL: strings.Replace(api.URL, "127.0.0.1", "localhost", 1) + "/v1", Model: "m1", PriceIn: 1, PriceOut: 10,
			Local: true, GoodAt: []string{"create", "plan"}, Edit: "allow", Run: "ask", Enabled: true}}
		c.Settings.SpendLimit = 1
	})
	defer e.Close()
	if err := e.SetKey("api", "secret"); err != nil {
		t.Fatal(err)
	}
	c := e.Config()
	c.Agents[0].Local = false // only https is accepted for services elsewhere
	if err := e.SetConfig(c); err == nil {
		t.Fatal("a key could be sent without encryption")
	}
	e.mu.Lock()
	e.cfg.Agents[0].Local = false // metered, for this test only
	e.mu.Unlock()
	e.CheckAgents(context.Background())
	id := must(e.Create("Make", "create", ""))
	if err := e.Start(id, "main", ""); err != nil {
		t.Fatal(err)
	}
	l := until(t, e, id, "permission", asks("permission"))
	if !strings.Contains(open1(l).Detail, "out.txt") {
		t.Fatal("the question doesn't show the command")
	}
	answerIt(t, e, l, "yes", "")
	l = until(t, e, id, "final", asks("final"))
	if r := l.Runs[0]; !strings.Contains(r.Output, "hello") || r.Reasoning != "full" || l.Spent < 1.09 || l.Spent > 1.11 {
		t.Fatalf("output %q, reasoning %q, spent %v", r.Output, r.Reasoning, l.Spent)
	}
	answerIt(t, e, l, "back", "more")
	before := calls.Load()
	l = until(t, e, id, "budget", asks("budget"))
	if calls.Load() != before {
		t.Fatal("it kept spending past the limit")
	}
	answerIt(t, e, l, "stop", "")
	until(t, e, id, "stopped", is("stopped"))
	// Pointing the agent at another host must not take the key along.
	c = e.Config()
	c.Agents[0].BaseURL = "https://other.example/v1"
	if e.HasKey(c.Agents[0]) {
		t.Fatal("the key followed the agent to another host")
	}
}

func TestWatchRestsAndRepeats(t *testing.T) {
	t.Parallel()
	e := open(t, t.TempDir(), nil)
	defer e.Close()
	id := must(e.Create("Watch prices", "watch", ""))
	e.Start(id, "", "")
	l := until(t, e, id, "change", asks("changed"))
	answerIt(t, e, l, "go", "")
	l = until(t, e, id, "rest", is("resting"))
	if left := l.NextAt - now(); left < 59*60000 || left > 60*60000 {
		t.Fatalf("rests for %d ms", left)
	}
	if err := e.Stop(id); err != nil {
		t.Fatal(err)
	}
}
