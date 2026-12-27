package agent

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/devalier/brainline/internal/config"
)

func collect(a config.Agent, dir string) (*[]Event, Job) {
	out := &[]Event{}
	return out, Job{Agent: a, Dir: dir, Budget: -1, Prompt: "hello", Emit: func(e Event) { *out = append(*out, e) },
		Ask: func(context.Context, string, string) (bool, error) { return false, nil }}
}
func texts(ev []Event, kind string) (s []string) {
	for _, e := range ev {
		if e.Kind == kind {
			s = append(s, e.Text)
		}
	}
	return
}

func TestCodexOutput(t *testing.T) {
	ev, j := collect(config.Agent{Type: config.Codex}, "/w")
	p := &parser{j: j}
	for _, l := range []string{
		`{"type":"thread.started","thread_id":"x"}`,
		`{"type":"item.completed","item":{"id":"1","type":"reasoning","text":"Look first"}}`,
		`{"type":"item.started","item":{"id":"2","type":"command_execution","command":"go test","aggregated_output":"","status":"in_progress"}}`,
		`{"type":"item.completed","item":{"id":"3","type":"file_change","changes":[{"path":"/w/a.go","kind":"update"}],"status":"completed"}}`,
		`{"type":"item.completed","item":{"id":"4","type":"agent_message","text":"All done"}}`,
		`{"type":"turn.completed","usage":{"input_tokens":10,"cached_input_tokens":2,"output_tokens":5}}`} {
		p.line([]byte(l))
	}
	if p.answer() != "All done" || !slices.Equal(texts(*ev, "action"), []string{"Ran go test", "Edited a.go"}) || !slices.Equal(texts(*ev, "reasoning"), []string{"Look first"}) {
		t.Fatalf("%q %v", p.answer(), *ev)
	}
}

func TestClaudeOutput(t *testing.T) {
	ev, j := collect(config.Agent{Type: config.Claude}, "/w")
	p := &parser{j: j}
	for _, l := range []string{
		`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"Hm"},{"type":"tool_use","name":"Read","input":{"file_path":"/w/a.txt"}}]},"parent_tool_use_id":null}`,
		`{"type":"rate_limit_event","rate_limit_info":{"unifiedWindows":{"five_hour":{"utilization":0.25}}}}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"Done.","total_cost_usd":0.5,"usage":{"input_tokens":6,"cache_read_input_tokens":4,"output_tokens":7}}`} {
		p.line([]byte(l))
	}
	if p.answer() != "Done." || texts(*ev, "action")[0] != "Read a.txt" || !strings.HasPrefix(texts(*ev, "plan")[0], "25%") {
		t.Fatalf("%q %v", p.answer(), *ev)
	}
	for _, e := range *ev {
		if e.Kind == "usage" && (e.Cost != 0 || e.In != 10) {
			t.Fatal("a plan was charged in dollars")
		}
	}
	p.line([]byte(`{"type":"result","subtype":"success","is_error":true,"result":"Not signed in"}`))
	if p.err != "Not signed in" {
		t.Fatal("an error was missed")
	}
}

func TestAntigravityOutput(t *testing.T) {
	_, j := collect(config.Agent{Type: config.Antigravity}, "/w")
	p := &parser{j: j}
	p.line([]byte(`{"event":"step_update","step_update":{"step_type":"agent_response","state":"ACTIVE","text_delta":"Hel"}}`))
	p.line([]byte(`{"event":"result","result":{"response":"Hello","usage":{"input_tokens":1}}}`))
	if p.answer() != "Hello" {
		t.Fatalf("%q", p.answer())
	}
}

func TestPlanLoginIsNotReplacedByAKey(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "x")
	a := config.Agent{Type: config.Claude}
	if slices.Contains(appEnv(a), "ANTHROPIC_API_KEY=x") {
		t.Fatal("the key would be used instead of the plan")
	}
	a.UseEnvKey = true
	if !slices.Contains(appEnv(a), "ANTHROPIC_API_KEY=x") {
		t.Fatal("the key was asked for but dropped")
	}
}

func TestMissingSafeAreaIsSaidUpFront(t *testing.T) {
	has := func(string) (string, error) { return "/x", nil }
	none := func(string) (string, error) { return "", os.ErrNotExist }
	if noSafeArea("linux", none) == "" || noSafeArea("windows", has) == "" || noSafeArea("linux", has) != "" || noSafeArea("darwin", none) != "" {
		t.Fatal("wrong answer")
	}
}

func TestCommandsNeverLeaveTheSafeArea(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	if excused(home, dir) {
		t.Fatal("nothing is excused here")
	}
	os.MkdirAll(filepath.Join(dir, ".claude"), 0o755)
	os.WriteFile(filepath.Join(dir, ".claude", "settings.json"), []byte(`{"sandbox":{"excludedCommands":["docker *"]}}`), 0o644)
	if !excused(home, filepath.Join(dir, "sub")) {
		t.Fatal("a command could skip the sandbox")
	}
}

func TestToolsStayInTheFolder(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "work")
	os.MkdirAll(filepath.Join(dir, ".git"), 0o755)
	os.WriteFile(filepath.Join(base, "secret"), []byte("s"), 0o644)
	os.Symlink(filepath.Join(base, "secret"), filepath.Join(dir, "link"))
	_, j := collect(config.Agent{Type: config.OpenAI, Edit: "allow", Run: "ask", Net: "allow"}, dir)
	for _, c := range [][2]string{{"read_file", `{"path":"../secret"}`}, {"read_file", `{"path":"link"}`}, {"write_file", `{"path":".git/hooks/x","content":"y"}`},
		{"write_file", `{"path":"a/../.GIT/config","content":"y"}`}, {"run_command", `{"command":"echo hi"}`}, {"open_web_page", `{"url":"http://127.0.0.1:1/"}`}, {"nothing", `{}`}} {
		if out, bad, err := use(context.Background(), j, c[0], c[1]); !bad || err != nil {
			t.Errorf("%v was allowed: %q", c, out)
		}
	}
	if out, bad, _ := use(context.Background(), j, "write_file", `{"path":"x/y.txt","content":"ok"}`); bad {
		t.Fatal(out)
	}
	if out, _, _ := use(context.Background(), j, "read_file", `{"path":"x/y.txt"}`); out != "ok" {
		t.Fatal(out)
	}
}

func TestOwnCommandAndStopping(t *testing.T) {
	dir := t.TempDir()
	_, j := collect(config.Agent{Name: "Mine", Type: config.Command, Command: "sh", Args: []string{"-c", "cat; echo \" from me\""}}, dir)
	if out, err := Run(context.Background(), j); err != nil || !strings.Contains(out, "hello from me") {
		t.Fatalf("%q %v", out, err)
	}
	j.Agent.Args = []string{"-c", "sleep 60 & echo $! > pid; wait"}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	begin := time.Now()
	if _, err := Run(ctx, j); err == nil || time.Since(begin) > 8*time.Second {
		t.Fatalf("stopping took %v: %v", time.Since(begin), err)
	}
}
