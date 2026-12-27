package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/devalier/brainline/internal/config"
)

const maxTurns = 80

const system = "You are one agent in a team. Work only on the step you are given, using your tools. You are working in a private copy of the folder. When you are finished, reply with your final answer and no tool calls."

// ---- Services with an OpenAI-style API: Fireworks, Gemini, OpenAI, Ollama, LM Studio and others.

type oaCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
	// Some services attach data to a call that has to be sent back with it.
	Extra json.RawMessage `json:"extra_content,omitempty"`
}
type oaMsg struct {
	Role       string   `json:"role"`
	Content    string   `json:"content"`
	ToolCalls  []oaCall `json:"tool_calls,omitempty"`
	ToolCallID string   `json:"tool_call_id,omitempty"`
}

func oaRequest(ctx context.Context, a config.Agent, key, method, path string, body any) (*http.Response, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(a.BaseURL, "/")+path, r)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	// Never carry the key to another host.
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return c.Do(req)
}

type apiError struct {
	code  int
	msg   string
	after time.Duration
}

func (e *apiError) Error() string { return e.msg }

func readError(res *http.Response) error {
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 4000))
	var m map[string]any
	msg := ""
	if json.Unmarshal(b, &m) == nil {
		if msg = str(m, "error", "message"); msg == "" {
			msg = str(m, "error")
		}
	}
	if msg == "" {
		msg = strings.TrimSpace(string(b))
	}
	hint := map[int]string{401: "The key was refused. ", 403: "The key isn't allowed to do this. ", 404: "The address or model wasn't found. ", 429: "The service is limiting you. "}[res.StatusCode]
	d, _ := time.ParseDuration(res.Header.Get("Retry-After") + "s")
	return &apiError{res.StatusCode, fmt.Sprintf("%s%s (%d)", hint, msg, res.StatusCode), d}
}

func runOpenAI(ctx context.Context, j Job) (string, error) {
	if j.Agent.Model == "" {
		return "", errors.New("choose a model for this agent first")
	}
	msgs := []oaMsg{{Role: "system", Content: system}, {Role: "user", Content: j.Prompt}}
	var tools []any
	for _, t := range toolsFor(j) {
		tools = append(tools, map[string]any{"type": "function", "function": map[string]any{"name": t.Name, "description": t.Desc,
			"parameters": map[string]any{"type": "object", "properties": t.schema(), "required": t.Order}}})
	}
	spent, cap := 0.0, true
	for turn := 0; turn < maxTurns; turn++ {
		body := map[string]any{"model": j.Agent.Model, "messages": msgs, "stream": true, "stream_options": map[string]any{"include_usage": true}}
		if len(tools) > 0 {
			body["tools"] = tools
		}
		limit, err := maxTokens(j, spent, 32000)
		if err != nil {
			return "", err
		}
		// Only send a limit when money depends on it: accepted names differ between services.
		if limit < 32000 && cap {
			body["max_tokens"] = limit
		}
		m, in, out, err := oaTurn(ctx, j, body)
		var ae *apiError
		if errors.As(err, &ae) && ae.code == 400 {
			low := strings.ToLower(ae.msg)
			if len(tools) > 0 && turn == 0 && strings.Contains(low, "tool") {
				tools = nil
				msgs[1].Content = j.Prompt + "\n\nYou have no tools. Put your whole result in your reply."
				j.Emit(Event{Kind: "notice", Text: "This model can't use tools, so it can only answer in text."})
				continue
			}
			if _, sent := body["max_tokens"]; sent && strings.Contains(low, "max_tokens") {
				return "", errors.New("this model doesn't accept a reply limit, so Brainline can't hold it to your spending limit. Raise the limit or use another model")
			}
		}
		cost, known := price(j.Agent, in, out)
		spent += cost
		if in+out > 0 {
			j.Emit(Event{Kind: "usage", In: in, Out: out, Cost: cost, CostKnown: known})
		}
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(m.Content) != "" {
			j.Emit(Event{Kind: "text", Text: m.Content})
		}
		if len(m.ToolCalls) == 0 {
			if strings.TrimSpace(m.Content) == "" {
				return "", errors.New("the model gave an empty answer")
			}
			return m.Content, nil
		}
		msgs = append(msgs, m)
		for _, c := range m.ToolCalls {
			res, _, err := use(ctx, j, c.Function.Name, c.Function.Arguments)
			if err != nil {
				return "", err
			}
			msgs = append(msgs, oaMsg{Role: "tool", ToolCallID: c.ID, Content: res})
		}
	}
	return "", fmt.Errorf("stopped after %d turns without finishing", maxTurns)
}

// oaTurn sends one request, trying again when the service is busy.
func oaTurn(ctx context.Context, j Job, body map[string]any) (m oaMsg, in, out int64, err error) {
	for try := 0; ; try++ {
		res, e := oaRequest(ctx, j.Agent, j.Key, "POST", "/chat/completions", body)
		if e == nil && res.StatusCode == 200 {
			defer res.Body.Close()
			return oaStream(ctx, j, res.Body)
		}
		if e == nil {
			e = readError(res)
		}
		if ctx.Err() != nil {
			return m, 0, 0, context.Cause(ctx)
		}
		var ae *apiError
		busy := errors.As(e, &ae) && (ae.code == 429 || ae.code >= 500)
		if !busy || try == 4 {
			return m, 0, 0, e
		}
		wait := max(ae.after, time.Duration(2<<try)*time.Second)
		if wait > 2*time.Minute {
			return m, 0, 0, e
		}
		j.Emit(Event{Kind: "notice", Text: fmt.Sprintf("The service is busy. Trying again in %d seconds.", int(wait.Seconds()))})
		select {
		case <-ctx.Done():
			return m, 0, 0, context.Cause(ctx)
		case <-time.After(wait):
		}
	}
}

func oaStream(ctx context.Context, j Job, r io.Reader) (m oaMsg, in, out int64, err error) {
	m.Role = "assistant"
	calls := map[int]*oaCall{}
	var text, think strings.Builder
	finish, done := "", false
	br := bufio.NewReaderSize(r, 1<<16)
	for {
		line, rerr := readLine(br, 8<<20)
		if d, ok := bytes.CutPrefix(bytes.TrimSpace(line), []byte("data:")); ok {
			d = bytes.TrimSpace(d)
			if string(d) == "[DONE]" {
				done = true
				break
			}
			var c struct {
				Choices []struct {
					Delta struct {
						Content   string `json:"content"`
						Reasoning string `json:"reasoning_content"`
						Reason2   string `json:"reasoning"`
						ToolCalls []struct {
							Index *int `json:"index"`
							oaCall
						} `json:"tool_calls"`
					} `json:"delta"`
					Finish string `json:"finish_reason"`
				} `json:"choices"`
				Usage *struct {
					In  int64 `json:"prompt_tokens"`
					Out int64 `json:"completion_tokens"`
				} `json:"usage"`
				Error any `json:"error"`
			}
			if json.Unmarshal(d, &c) == nil {
				if c.Error != nil {
					return m, in, out, fmt.Errorf("the service reported: %v", c.Error)
				}
				if c.Usage != nil {
					in, out = c.Usage.In, c.Usage.Out
				}
				for _, ch := range c.Choices {
					if ch.Finish != "" {
						finish = ch.Finish
					}
					text.WriteString(ch.Delta.Content)
					think.WriteString(ch.Delta.Reasoning + ch.Delta.Reason2)
					n := len(ch.Delta.Content) + len(ch.Delta.Reasoning) + len(ch.Delta.Reason2)
					for i, t := range ch.Delta.ToolCalls {
						if t.Index != nil {
							i = *t.Index
						}
						cur := calls[i]
						if cur == nil {
							cur = &oaCall{Type: "function"}
							calls[i] = cur
						}
						if t.ID != "" {
							cur.ID = t.ID
						}
						if len(t.Extra) > 0 {
							cur.Extra = t.Extra
						}
						cur.Function.Name += t.Function.Name
						cur.Function.Arguments += t.Function.Arguments
						n += len(t.Function.Arguments)
					}
					if n > 0 {
						j.Emit(Event{Kind: "activity", N: n})
					}
				}
			}
		}
		if rerr != nil {
			if ctx.Err() != nil {
				return m, in, out, context.Cause(ctx)
			}
			if rerr != io.EOF {
				return m, in, out, rerr
			}
			break
		}
	}
	if !done && finish == "" {
		return m, in, out, errors.New("the connection closed before the answer was complete")
	}
	if finish == "length" {
		if j.Budget >= 0 && j.Agent.PriceOut > 0 {
			return m, in, out, ErrBudget
		}
		return m, in, out, errors.New("the answer was cut off because it was too long")
	}
	if finish == "content_filter" {
		return m, in, out, errors.New("the service declined to answer")
	}
	if think.Len() > 0 {
		j.Emit(Event{Kind: "reasoning", Text: think.String(), Full: true})
	}
	m.Content = text.String()
	keys := make([]int, 0, len(calls))
	for k := range calls {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	for _, k := range keys {
		c := calls[k]
		if c.ID == "" {
			c.ID = fmt.Sprintf("call_%d", k)
		}
		if c.Function.Arguments == "" {
			c.Function.Arguments = "{}"
		}
		m.ToolCalls = append(m.ToolCalls, *c)
	}
	return m, in, out, nil
}

// ---- Anthropic, through its official library.

func anthropicClient(a config.Agent, key string) anthropic.Client {
	opts := []option.RequestOption{option.WithoutEnvironmentDefaults(), option.WithAPIKey(key), option.WithMaxRetries(4)}
	if a.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(a.BaseURL))
	}
	return anthropic.NewClient(opts...)
}

func runAnthropic(ctx context.Context, j Job) (string, error) {
	if j.Agent.Model == "" {
		return "", errors.New("choose a model for this agent first")
	}
	if j.Key == "" {
		return "", errors.New("add an API key for this agent first")
	}
	client := anthropicClient(j.Agent, j.Key)
	var tools []anthropic.ToolUnionParam
	for _, t := range toolsFor(j) {
		tools = append(tools, anthropic.ToolUnionParam{OfTool: &anthropic.ToolParam{Name: t.Name, Description: anthropic.String(t.Desc),
			InputSchema: anthropic.ToolInputSchemaParam{Properties: t.schema(), Required: t.Order}}})
	}
	p := anthropic.MessageNewParams{
		Model:    anthropic.Model(j.Agent.Model),
		System:   []anthropic.TextBlockParam{{Text: system}},
		Messages: []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(j.Prompt))},
		Tools:    tools, CacheControl: anthropic.NewCacheControlEphemeralParam(),
	}
	if j.Agent.Thinking {
		p.Thinking = anthropic.ThinkingConfigParamUnion{OfAdaptive: &anthropic.ThinkingConfigAdaptiveParam{Display: anthropic.ThinkingConfigAdaptiveDisplaySummarized}}
	}
	spent := 0.0
	for turn := 0; turn < maxTurns; turn++ {
		limit, err := maxTokens(j, spent, 32000)
		if err != nil {
			return "", err
		}
		p.MaxTokens = limit
		stream := client.Messages.NewStreaming(ctx, p)
		var msg anthropic.Message
		var bad error
		for stream.Next() {
			ev := stream.Current()
			if bad = msg.Accumulate(ev); bad != nil {
				break
			}
			if n := len(ev.Delta.Text) + len(ev.Delta.Thinking) + len(ev.Delta.PartialJSON); n > 0 {
				j.Emit(Event{Kind: "activity", N: n})
			}
		}
		if bad == nil {
			bad = stream.Err()
		}
		stream.Close()
		// Text kept in the cache is read at a tenth of the price and stored at a quarter more.
		u := msg.Usage
		in := u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens
		if in+u.OutputTokens > 0 {
			cost, known := price(j.Agent, u.InputTokens+u.CacheReadInputTokens/10+u.CacheCreationInputTokens*5/4, u.OutputTokens)
			spent += cost
			j.Emit(Event{Kind: "usage", In: in, Out: u.OutputTokens, Cost: cost, CostKnown: known})
		}
		if ctx.Err() != nil {
			return "", context.Cause(ctx)
		}
		if bad != nil {
			return "", bad
		}
		var text strings.Builder
		var results []anthropic.ContentBlockParamUnion
		for _, b := range msg.Content {
			switch b.Type {
			case "thinking":
				if b.Thinking != "" {
					j.Emit(Event{Kind: "reasoning", Text: b.Thinking})
				}
			case "text":
				text.WriteString(b.Text)
				j.Emit(Event{Kind: "text", Text: b.Text})
			}
		}
		switch msg.StopReason {
		case anthropic.StopReasonToolUse:
			for _, b := range msg.Content {
				if b.Type == "tool_use" {
					res, isErr, err := use(ctx, j, b.Name, string(b.Input))
					if err != nil {
						return "", err
					}
					results = append(results, anthropic.NewToolResultBlock(b.ID, res, isErr))
				}
			}
			p.Messages = append(p.Messages, msg.ToParam(), anthropic.NewUserMessage(results...))
		case anthropic.StopReasonEndTurn, anthropic.StopReasonStopSequence:
			if strings.TrimSpace(text.String()) == "" {
				return "", errors.New("the model gave an empty answer")
			}
			return text.String(), nil
		case anthropic.StopReasonMaxTokens:
			if limit < 32000 {
				return "", ErrBudget
			}
			return "", errors.New("the answer was cut off because it was too long")
		case anthropic.StopReasonRefusal:
			return "", errors.New("the model declined this request")
		default:
			return "", fmt.Errorf("the model stopped early: %s", strings.ReplaceAll(string(msg.StopReason), "_", " "))
		}
	}
	return "", fmt.Errorf("stopped after %d turns without finishing", maxTurns)
}

// Models asks the service which models this key can use. It costs nothing.
func Models(ctx context.Context, a config.Agent, key string) ([]string, error) {
	out := []string{}
	if a.Type == config.Anthropic {
		if key == "" {
			return nil, errors.New("add an API key first")
		}
		c := anthropicClient(a, key)
		it := c.Models.ListAutoPaging(ctx, anthropic.ModelListParams{})
		for it.Next() {
			out = append(out, it.Current().ID)
		}
		return out, it.Err()
	}
	res, err := oaRequest(ctx, a, key, "GET", "/models", nil)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 {
		return nil, readError(res)
	}
	defer res.Body.Close()
	var m struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&m); err != nil {
		return nil, errors.New("the address answered, but not with a list of models")
	}
	for _, d := range m.Data {
		out = append(out, strings.TrimPrefix(d.ID, "models/"))
	}
	sort.Strings(out)
	return out, nil
}
