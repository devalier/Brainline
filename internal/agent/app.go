package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/devalier/brainline/internal/config"
)

// Find locates an app, also in the usual install folders that a program
// started from a desktop may not have on its path.
func Find(command string) (string, error) {
	if p, err := exec.LookPath(command); err == nil {
		return filepath.Abs(p)
	}
	if !strings.ContainsAny(command, `/\`) {
		home, _ := os.UserHomeDir()
		for _, d := range []string{home + "/.local/bin", home + "/bin", "/opt/homebrew/bin", "/usr/local/bin", home + "/.npm-global/bin", home + "/.bun/bin", home + "/go/bin"} {
			if p, err := exec.LookPath(filepath.Join(d, command)); err == nil {
				return p, nil
			}
		}
	}
	return "", fmt.Errorf("%q isn't installed, or Brainline can't find it", command)
}

// These make an app use an API account instead of the plan you signed in with.
var keyVars = map[string][]string{
	config.Claude:      {"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY"},
	config.Codex:       {"OPENAI_API_KEY", "CODEX_API_KEY"},
	config.Antigravity: {"GEMINI_API_KEY", "GOOGLE_API_KEY"},
}

func appEnv(a config.Agent) []string {
	drop := []string{"CLAUDECODE"}
	if !a.UseEnvKey {
		drop = append(drop, keyVars[a.Type]...)
	}
	return slices.DeleteFunc(os.Environ(), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return slices.Contains(drop, k)
	})
}

var helpCache sync.Map

// supports checks the installed version's own help text for an option.
func supports(bin, sub, flag string) bool {
	key := bin + "\x00" + sub
	v, ok := helpCache.Load(key)
	if !ok {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		args := append(strings.Fields(sub), "--help")
		b, _ := exec.CommandContext(ctx, bin, args...).CombinedOutput()
		v = string(b)
		if len(b) > 0 {
			helpCache.Store(key, v)
		}
	}
	return strings.Contains(v.(string), flag)
}

// claudeSandbox runs commands without questions, but only inside Claude Code's
// own sandbox. If the sandbox can't start, Claude Code refuses to run.
const claudeSandbox = `{"sandbox":{"enabled":true,"autoAllowBashIfSandboxed":true,"failIfUnavailable":true,"allowUnsandboxedCommands":false}}`

// excused says whether any Claude Code settings let commands skip the sandbox.
// Settings that can't be read count as yes.
func excused(home, dir string) bool {
	files := []string{filepath.Join(home, ".claude", "settings.json")}
	if c := os.Getenv("CLAUDE_CONFIG_DIR"); c != "" {
		files = append(files, filepath.Join(c, "settings.json"))
	}
	for d := dir; ; d = filepath.Dir(d) {
		files = append(files, filepath.Join(d, ".claude", "settings.json"), filepath.Join(d, ".claude", "settings.local.json"))
		if filepath.Dir(d) == d {
			break
		}
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || strings.Contains(string(b), "excludedCommands") || strings.Contains(string(b), `\u`) {
			return true
		}
	}
	return false
}

// appArgs builds the command line. The prompt goes to standard input when
// stdin is true.
func appArgs(bin string, j Job) (args []string, stdin bool) {
	a := j.Agent
	model := func(flag string) {
		if a.Model != "" {
			args = append(args, flag, a.Model)
		}
	}
	switch a.Type {
	case config.Claude:
		args = []string{"-p", "--output-format", "stream-json", "--verbose", "--include-partial-messages", "--permission-mode", "dontAsk"}
		allow, deny := []string{"Read", "Glob", "Grep"}, []string{}
		put := func(ok bool, tools ...string) {
			if ok {
				allow = append(allow, tools...)
			} else {
				deny = append(deny, tools...)
			}
		}
		put(a.Edit == "allow", "Edit", "Write", "NotebookEdit")
		put(a.Net == "allow", "WebSearch", "WebFetch")
		switch a.Run {
		case "allow":
			allow = append(allow, "Bash")
		case "sandbox":
			set := claudeSandbox
			if a.Net == "allow" { // so installing packages works too
				set = strings.Replace(set, `"enabled":true`, `"enabled":true,"network":{"allowedDomains":["*"]}`, 1)
			}
			args = append(args, "--settings", set)
			deny = append(deny, "Edit(.claude/settings*.json)")
			// Claude Code still refuses some harmless shapes of command, and then
			// gives up on all of them. Allowing Bash is safe only while nothing
			// is excused from the sandbox.
			if home, err := os.UserHomeDir(); err == nil && !excused(home, j.Dir) {
				allow = append(allow, "Bash")
			}
		default:
			deny = append(deny, "Bash")
		}
		args = append(args, "--allowedTools", strings.Join(allow, ","))
		if len(deny) > 0 {
			args = append(args, "--disallowedTools", strings.Join(deny, ","))
		}
		if a.UseEnvKey && j.Budget >= 0 {
			args = append(args, "--max-budget-usd", strconv.FormatFloat(max(0.01, j.Budget), 'f', 2, 64))
		}
		model("--model")
		return append(args, a.Args...), true
	case config.Codex:
		mode := "workspace-write"
		if a.Edit != "allow" {
			mode = "read-only"
		}
		args = []string{"exec", "--json", "--skip-git-repo-check", "--sandbox", mode}
		if supports(bin, "exec", "--web-search") {
			if a.Net == "allow" {
				args = append(args, "--web-search", "live")
			} else {
				args = append(args, "--web-search", "disabled")
			}
		}
		if supports(bin, "exec", "--reasoning-summary") {
			args = append(args, "--reasoning-summary", "auto")
		}
		model("--model")
		return append(append(args, a.Args...), "-"), true
	case config.Antigravity:
		if supports(bin, "", "--output-format") {
			args = append(args, "--output-format", "stream-json")
		}
		if supports(bin, "", "--mode") {
			if a.Edit == "allow" {
				args = append(args, "--mode", "accept-edits")
			} else {
				args = append(args, "--mode", "plan")
			}
		}
		if a.Run == "sandbox" && supports(bin, "", "--sandbox") {
			args = append(args, "--sandbox")
		}
		model("--model")
		return append(append(args, a.Args...), "-p", argPrompt(j)), false
	}
	stdin = true
	for _, s := range a.Args {
		if strings.Contains(s, "{prompt}") {
			stdin = false
			s = strings.ReplaceAll(s, "{prompt}", argPrompt(j))
		}
		args = append(args, strings.NewReplacer("{dir}", j.Dir, "{model}", a.Model).Replace(s))
	}
	return args, stdin
}

// argPrompt moves a very long prompt to a file, because command lines have a size limit.
func argPrompt(j Job) string {
	if len(j.Prompt) < 24000 {
		return j.Prompt
	}
	dir := filepath.Join(j.Dir, ".brainline")
	if os.MkdirAll(dir, 0o755) == nil {
		f := filepath.Join(dir, fmt.Sprintf("prompt-%d.md", time.Now().UnixNano()))
		if os.WriteFile(f, []byte(j.Prompt), 0o644) == nil {
			return "Read the file " + f + " and follow the instructions in it exactly."
		}
	}
	return clip(j.Prompt, 24000)
}

func runApp(ctx context.Context, j Job) (string, error) {
	bin, err := Find(j.Agent.Command)
	if err != nil {
		return "", err
	}
	args, stdin := appArgs(bin, j)
	c := exec.CommandContext(ctx, bin, args...)
	c.Dir, c.Env = j.Dir, appEnv(j.Agent)
	c.WaitDelay = 5 * time.Second
	group(c)
	if stdin {
		c.Stdin = strings.NewReader(j.Prompt)
	}
	var stderr tail
	c.Stderr = &stderr
	out, err := c.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := c.Start(); err != nil {
		return "", err
	}
	defer killGroup(c)
	// If a stopped agent leaves programs behind that keep the output open, end them too.
	defer context.AfterFunc(ctx, func() {
		time.Sleep(4 * time.Second)
		killGroup(c)
		out.Close()
	})()
	p := &parser{j: j}
	r := bufio.NewReaderSize(out, 1<<16)
	for {
		line, rerr := readLine(r, 16<<20)
		if len(bytes.TrimSpace(line)) > 0 {
			p.line(line)
		}
		if rerr != nil {
			break
		}
	}
	err = c.Wait()
	if ctx.Err() != nil {
		return p.answer(), context.Cause(ctx)
	}
	if p.err != "" {
		return p.answer(), errors.New(p.err)
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = clip(strings.TrimSpace(p.answer()), 600)
		}
		return p.answer(), fmt.Errorf("%s stopped with an error: %s", j.Agent.Name, strings.TrimSpace(msg+" ("+err.Error()+")"))
	}
	if strings.TrimSpace(p.answer()) == "" {
		msg := strings.TrimSpace(stderr.String())
		return "", fmt.Errorf("%s finished without an answer. %s", j.Agent.Name, msg)
	}
	return p.answer(), nil
}

// readLine reads one line and drops whatever is beyond limit.
func readLine(r *bufio.Reader, limit int) ([]byte, error) {
	var b []byte
	for {
		part, err := r.ReadSlice('\n')
		if len(b) < limit {
			b = append(b, part...)
		}
		if err != bufio.ErrBufferFull {
			return b, err
		}
	}
}

type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 4000 {
		t.b = t.b[len(t.b)-4000:]
	}
	return len(p), nil
}
func (t *tail) String() string { return string(t.b) }

// parser turns each app's output into events.
type parser struct {
	j     Job
	final string // the answer the app marked as final
	text  string // the last text it wrote
	plain strings.Builder
	err   string
	delta bool
}

func (p *parser) answer() string {
	for _, s := range []string{p.final, p.text} {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return p.plain.String()
}

func (p *parser) line(b []byte) {
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		if p.j.Agent.Type == config.Command || p.j.Agent.Type == config.Antigravity {
			if p.plain.Len() < 1<<20 {
				p.plain.Write(b)
			}
			p.j.Emit(Event{Kind: "text", Text: strings.TrimRight(string(b), "\r\n")})
			p.j.Emit(Event{Kind: "activity", N: len(b)})
		}
		return
	}
	switch p.j.Agent.Type {
	case config.Claude:
		p.claude(m)
	case config.Codex:
		p.codex(m)
	case config.Antigravity:
		p.antigravity(m)
	default:
		p.generic(m, b)
	}
}

func str(m map[string]any, path ...string) string {
	var v any = m
	for _, k := range path {
		o, ok := v.(map[string]any)
		if !ok {
			return ""
		}
		v = o[k]
	}
	s, _ := v.(string)
	return s
}
func num(m map[string]any, path ...string) float64 {
	var v any = m
	for _, k := range path {
		o, ok := v.(map[string]any)
		if !ok {
			return 0
		}
		v = o[k]
	}
	f, _ := v.(float64)
	return f
}
func list(v any) []map[string]any {
	a, _ := v.([]any)
	out := make([]map[string]any, 0, len(a))
	for _, x := range a {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}
func obj(v any) map[string]any { m, _ := v.(map[string]any); return m }

func (p *parser) say(s string) {
	if strings.TrimSpace(s) != "" {
		p.text = s
		p.j.Emit(Event{Kind: "text", Text: s})
	}
}
func (p *parser) act(s string) { p.j.Emit(Event{Kind: "action", Text: clip(s, 4000)}) }
func (p *parser) think(s string) {
	if strings.TrimSpace(s) != "" {
		p.j.Emit(Event{Kind: "reasoning", Text: s})
	}
}

func (p *parser) claude(m map[string]any) {
	sub, _ := m["parent_tool_use_id"].(string)
	switch str(m, "type") {
	case "stream_event":
		d := obj(obj(m["event"])["delta"])
		n := len(str(d, "text")) + len(str(d, "thinking")) + len(str(d, "partial_json"))
		if n > 0 {
			p.delta = true
			p.j.Emit(Event{Kind: "activity", N: n})
		}
	case "assistant":
		for _, c := range list(obj(m["message"])["content"]) {
			switch str(c, "type") {
			case "text":
				if sub == "" {
					p.say(str(c, "text"))
				}
			case "thinking":
				p.think(str(c, "thinking"))
			case "tool_use", "server_tool_use":
				p.act(claudeTool(str(c, "name"), obj(c["input"]), p.j.Dir))
			}
		}
		if !p.delta {
			p.j.Emit(Event{Kind: "activity", N: 200})
		}
	case "system":
		if str(m, "subtype") == "api_retry" {
			p.j.Emit(Event{Kind: "notice", Text: "Trying again: " + strings.ReplaceAll(str(m, "error"), "_", " ")})
		}
	case "rate_limit_event":
		w := obj(obj(m["rate_limit_info"])["unifiedWindows"])
		var parts []string
		for _, x := range [][2]string{{"five_hour", "5-hour limit"}, {"seven_day", "weekly limit"}} {
			if o := obj(w[x[0]]); o != nil {
				parts = append(parts, fmt.Sprintf("%.0f%% of the %s", num(o, "utilization")*100, x[1]))
			}
		}
		if len(parts) > 0 {
			p.j.Emit(Event{Kind: "plan", Text: strings.Join(parts, ", ") + " used"})
		}
	case "result":
		p.final = str(m, "result")
		u := obj(m["usage"])
		e := Event{Kind: "usage", In: int64(num(u, "input_tokens") + num(u, "cache_creation_input_tokens") + num(u, "cache_read_input_tokens")), Out: int64(num(u, "output_tokens"))}
		if p.j.Agent.UseEnvKey {
			e.Cost, e.CostKnown = num(m, "total_cost_usd"), true
		}
		p.j.Emit(e)
		seen := map[string]bool{}
		for _, d := range list(m["permission_denials"]) {
			if t := str(d, "tool_name"); t != "" && !seen[t] {
				seen[t] = true
				p.j.Emit(Event{Kind: "notice", Text: "Not allowed by your settings: " + claudeTool(t, obj(d["tool_input"]), p.j.Dir)})
			}
		}
		if bad, _ := m["is_error"].(bool); bad {
			if p.err = p.final; p.err == "" {
				p.err = "Claude Code stopped: " + strings.ReplaceAll(str(m, "subtype"), "_", " ")
			}
		}
	}
}

func rel(dir, p string) string {
	if r, err := filepath.Rel(dir, p); err == nil && !strings.HasPrefix(r, "..") {
		return r
	}
	return p
}

func claudeTool(name string, in map[string]any, dir string) string {
	switch name {
	case "Read":
		return "Read " + rel(dir, str(in, "file_path"))
	case "Write":
		return "Wrote " + rel(dir, str(in, "file_path"))
	case "Edit", "NotebookEdit":
		return "Edited " + rel(dir, str(in, "file_path")+str(in, "notebook_path"))
	case "Bash":
		return "Ran " + str(in, "command")
	case "Glob", "Grep":
		return "Searched files for " + str(in, "pattern")
	case "WebSearch", "web_search":
		return "Searched the web for " + str(in, "query")
	case "WebFetch":
		return "Opened " + str(in, "url")
	}
	b, _ := json.Marshal(in)
	return "Used " + name + " " + clip(string(b), 300)
}

func (p *parser) codex(m map[string]any) {
	switch t := str(m, "type"); t {
	case "item.started", "item.completed", "item.updated":
		it := obj(m["item"])
		b, _ := json.Marshal(it)
		p.j.Emit(Event{Kind: "activity", N: min(len(b), 2000)})
		kind := str(it, "type")
		if t == "item.started" && kind == "command_execution" {
			p.act("Ran " + str(it, "command"))
		}
		if t != "item.completed" {
			return
		}
		switch kind {
		case "agent_message":
			p.say(str(it, "text"))
			if str(it, "phase") == "final_answer" {
				p.final = str(it, "text")
			}
		case "reasoning":
			p.think(str(it, "text"))
		case "command_execution":
			if num(it, "exit_code") != 0 {
				p.act(fmt.Sprintf("Command ended with code %.0f", num(it, "exit_code")))
			}
		case "file_change":
			verb := map[string]string{"add": "Wrote ", "delete": "Deleted ", "update": "Edited "}
			for _, c := range list(it["changes"]) {
				p.act(verb[str(c, "kind")] + rel(p.j.Dir, str(c, "path")))
			}
		case "web_search":
			p.act("Searched the web for " + str(it, "query"))
		case "mcp_tool_call":
			p.act("Used " + str(it, "server") + " " + str(it, "tool"))
		case "error":
			p.j.Emit(Event{Kind: "notice", Text: str(it, "message")})
		}
	case "turn.completed":
		p.j.Emit(Event{Kind: "usage", In: int64(num(m, "usage", "input_tokens")), Out: int64(num(m, "usage", "output_tokens"))})
	case "turn.failed":
		p.err = "Codex stopped: " + str(m, "error", "message")
	case "error":
		p.j.Emit(Event{Kind: "notice", Text: str(m, "message")})
	}
}

// antigravity reads the shape described in third-party notes: one object per
// line whose "event" names it. Anything unknown is ignored.
func (p *parser) antigravity(m map[string]any) {
	ev := str(m, "event")
	if ev == "" {
		ev = str(m, "type")
	}
	body := obj(m[ev])
	if body == nil {
		body = m
	}
	switch ev {
	case "step_update":
		d := str(body, "text_delta")
		p.j.Emit(Event{Kind: "activity", N: max(20, len(d))})
		if d != "" && p.plain.Len() < 1<<20 {
			p.plain.WriteString(d)
		}
		if state := str(body, "state"); str(body, "step_type") == "tool" && (state == "DONE" || state == "ERROR") {
			name := str(body, "tool_name")
			if name == "" {
				name = str(body, "tool", "name")
			}
			b, _ := json.Marshal(body)
			if name == "" {
				name = clip(string(b), 300)
			}
			p.act("Used " + name)
		} else if state == "DONE" && str(body, "step_type") == "agent_response" {
			t := str(body, "text")
			if t == "" {
				t = p.plain.String()
			}
			p.say(t)
			p.plain.Reset()
		}
		p.think(str(body, "thinking_delta"))
	case "result":
		p.result(body)
	default:
		if ev == "" {
			p.result(m)
		}
	}
}

func (p *parser) result(m map[string]any) {
	for _, k := range []string{"response", "result", "text", "output"} {
		if s := str(m, k); s != "" {
			p.final = s
			break
		}
	}
	u := obj(m["usage"])
	if u != nil {
		p.j.Emit(Event{Kind: "usage", In: int64(num(u, "input_tokens")), Out: int64(num(u, "output_tokens"))})
	}
	for _, d := range list(m["denied_actions"]) {
		b, _ := json.Marshal(d)
		p.j.Emit(Event{Kind: "notice", Text: "Not allowed: " + clip(string(b), 300)})
	}
	if e := str(m, "error"); e != "" {
		p.err = e
	} else if e := str(m, "error", "message"); e != "" {
		p.err = e
	}
}

// generic accepts simple JSON lines from your own command:
// {"type":"action|reasoning|text|result|error","text":"..."}
func (p *parser) generic(m map[string]any, raw []byte) {
	t := str(m, "text")
	p.j.Emit(Event{Kind: "activity", N: len(raw)})
	switch str(m, "type") {
	case "action":
		p.act(t)
	case "reasoning":
		p.j.Emit(Event{Kind: "reasoning", Text: t, Full: true})
	case "text":
		p.say(t)
	case "error":
		p.err = t
	case "result":
		p.result(m)
	default:
		p.plain.Write(raw)
	}
}

// Shell runs one command you configured and returns its output.
func Shell(ctx context.Context, dir, command string, emit func(Event)) (string, error) {
	name, args := shell(command)
	c := exec.CommandContext(ctx, name, args...)
	c.Dir, c.WaitDelay = dir, 5*time.Second
	c.Env = slices.DeleteFunc(os.Environ(), func(s string) bool { return strings.HasPrefix(s, "CLAUDECODE=") })
	group(c)
	pr, pw := io.Pipe()
	c.Stdout, c.Stderr = pw, pw
	var buf bytes.Buffer
	done := make(chan struct{})
	go func() {
		defer close(done)
		b := make([]byte, 8192)
		for {
			n, err := pr.Read(b)
			if n > 0 {
				buf.Write(b[:n])
				if buf.Len() > 1<<20 {
					buf.Next(buf.Len() - 1<<19)
				}
				emit(Event{Kind: "activity", N: n})
			}
			if err != nil {
				return
			}
		}
	}()
	err := c.Run()
	killGroup(c)
	pw.Close()
	<-done
	if ctx.Err() != nil {
		return buf.String(), context.Cause(ctx)
	}
	return buf.String(), err
}

// OS is shown on screen so people know what the sandbox options mean.
const OS = runtime.GOOS
