// Package modeltest runs health tests against a model server: speed, usable context,
// tool calling and JSON output. Tests only run when asked: they load models and use compute.
package modeltest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"strings"
	"time"

	"github.com/johnyeboahregno/regno-pulse/internal/core"
	"github.com/johnyeboahregno/regno-pulse/internal/sysinfo"
)

// Test names.
const (
	Speed   = "speed"
	Context = "context"
	Tools   = "tools"
	JSON    = "json"
)

// All tests in the order they run.
var All = []string{Speed, JSON, Tools, Context}

// Request says what to test.
type Request struct {
	Endpoint string   `json:"endpoint"` // root, e.g. http://127.0.0.1:8080
	Model    string   `json:"model"`    // "" = the loaded or first model
	Tests    []string `json:"tests"`    // "" = All
	Contexts []int    `json:"contexts"` // for the context test; default 8K, 32K, 64K
}

// Result of one run.
type Result struct {
	Endpoint string       `json:"endpoint"`
	Model    string       `json:"model"`
	Started  time.Time    `json:"started"`
	Checks   []core.Check `json:"checks"`
	// Speed numbers (0 if not measured).
	FirstTokenMS int64   `json:"firstTokenMs,omitempty"`
	ReadTokPerS  float64 `json:"readTokPerS,omitempty"`
	WriteTokPerS float64 `json:"writeTokPerS,omitempty"`
	MaxContextOK int     `json:"maxContextOk,omitempty"`
}

// Worst level of the result's checks.
func (r *Result) Worst() core.Level {
	w := core.OK
	for _, c := range r.Checks {
		if c.Level > w {
			w = c.Level
		}
	}
	return w
}

var client = &http.Client{Transport: &http.Transport{Proxy: nil}}

type tester struct {
	ep    *core.Endpoint
	model string
	out   io.Writer
	res   *Result
}

func (t *tester) say(f string, a ...any) {
	if t.out != nil {
		fmt.Fprintf(t.out, f+"\n", a...)
	}
}

func (t *tester) add(l core.Level, name, detail, advice string) {
	t.res.Checks = append(t.res.Checks, core.Check{Level: l, Component: "modeltest", Name: name, Detail: detail, Advice: advice})
	t.say("[%s] %s: %s", l, name, detail)
}

// Run runs the requested tests. Progress goes to out, line by line.
func Run(ctx context.Context, env *sysinfo.Env, ep *core.Endpoint, req Request, out io.Writer) (*Result, error) {
	if !ep.Ready {
		return nil, fmt.Errorf("%s is not ready (%s)", ep.Root, ep.State)
	}
	if ep.Engine == "openwebui" {
		return nil, fmt.Errorf("%s is Open WebUI; test the engine behind it instead", ep.Root)
	}
	t := &tester{ep: ep, out: out, res: &Result{Endpoint: ep.Root, Started: time.Now()}}
	t.model = req.Model
	if t.model == "" {
		t.model = pickModel(ctx, env, ep)
	}
	if t.model == "" {
		return nil, fmt.Errorf("%s lists no models to test", ep.Root)
	}
	t.res.Model = t.model
	tests := req.Tests
	if len(tests) == 0 {
		tests = All
	}
	t.say("Testing %s on %s (%s)", t.model, ep.Root, ep.Engine)
	for _, name := range tests {
		if ctx.Err() != nil {
			return t.res, ctx.Err()
		}
		switch name {
		case Speed:
			t.speed(ctx)
		case JSON:
			t.json(ctx)
		case Tools:
			t.tools(ctx)
		case Context:
			sizes := req.Contexts
			if len(sizes) == 0 {
				sizes = []int{8192, 32768, 65536}
			}
			t.context(ctx, sizes)
		default:
			return t.res, fmt.Errorf("unknown test %q (have: %s)", name, strings.Join(All, ", "))
		}
	}
	return t.res, nil
}

func pickModel(ctx context.Context, env *sysinfo.Env, ep *core.Endpoint) string {
	if len(ep.Loaded) > 0 {
		return ep.Loaded[0]
	}
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if env.HTTP(ctx, ep.Root+"/v1/models", ep.APIKey(), 5*time.Second, nil).JSON(&list) && len(list.Data) > 0 {
		return list.Data[0].ID
	}
	return ""
}

// ---- chat API ----

type message struct {
	Role      string     `json:"role"`
	Content   string     `json:"content"`
	ToolCalls []toolCall `json:"tool_calls,omitempty"`
}

type toolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
}

type timings struct { // llama.cpp
	PromptN         int     `json:"prompt_n"`
	PromptPerSecond float64 `json:"prompt_per_second"`
	PredictedN      int     `json:"predicted_n"`
	PredictedPerSec float64 `json:"predicted_per_second"`
}

type chatReply struct {
	Choices []struct {
		Message      message `json:"message"`
		Delta        message `json:"delta"`
		FinishReason string  `json:"finish_reason"`
	} `json:"choices"`
	Usage   *usage   `json:"usage"`
	Timings *timings `json:"timings"`
	Error   any      `json:"error"`
}

func (t *tester) post(ctx context.Context, body map[string]any, timeout time.Duration) (*http.Response, context.CancelFunc, error) {
	body["model"] = t.model
	b, _ := json.Marshal(body)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.ep.Root+"/v1/chat/completions", bytes.NewReader(b))
	if err != nil {
		cancel()
		return nil, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if k := t.ep.APIKey(); k != "" {
		req.Header.Set("Authorization", "Bearer "+k)
	}
	resp, err := client.Do(req)
	if err != nil {
		cancel()
		if ctx.Err() == context.DeadlineExceeded {
			return nil, nil, fmt.Errorf("no answer within %s", timeout)
		}
		return nil, nil, err
	}
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 2000))
		resp.Body.Close()
		cancel()
		return nil, nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, core.Scrub(strings.TrimSpace(string(msg))))
	}
	return resp, cancel, nil
}

func (t *tester) chat(ctx context.Context, body map[string]any, timeout time.Duration) (*chatReply, time.Duration, error) {
	start := time.Now()
	resp, cancel, err := t.post(ctx, body, timeout)
	if err != nil {
		return nil, time.Since(start), err
	}
	defer cancel()
	defer resp.Body.Close()
	var r chatReply
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return nil, time.Since(start), fmt.Errorf("reply is not JSON: %v", err)
	}
	if len(r.Choices) == 0 {
		return nil, time.Since(start), fmt.Errorf("reply has no choices")
	}
	return &r, time.Since(start), nil
}

// ---- tests ----

func (t *tester) speed(ctx context.Context) {
	t.say("Speed: asking for a short story (streamed)...")
	prompt := "Write a short story of about 150 words about a lighthouse keeper."
	start := time.Now()
	resp, cancel, err := t.post(ctx, map[string]any{
		"messages": []message{{Role: "user", Content: prompt}}, "max_tokens": 256, "temperature": 0.7, "stream": true,
		"stream_options": map[string]any{"include_usage": true},
	}, 5*time.Minute)
	if err != nil {
		t.add(core.Fail, "Speed", "The model did not answer: "+err.Error(), "Check the engine's log; the model may not fit in memory.")
		return
	}
	defer cancel()
	defer resp.Body.Close()
	var first time.Duration
	chunks := 0
	var u *usage
	var tm *timings
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}
		var r chatReply
		if json.Unmarshal([]byte(data), &r) != nil {
			continue
		}
		if r.Usage != nil {
			u = r.Usage
		}
		if r.Timings != nil {
			tm = r.Timings
		}
		for _, c := range r.Choices {
			if c.Delta.Content != "" {
				if first == 0 {
					first = time.Since(start)
				}
				chunks++
			}
		}
	}
	total := time.Since(start)
	if first == 0 {
		t.add(core.Fail, "Speed", "The model answered with no text", "Check the engine's log.")
		return
	}
	t.res.FirstTokenMS = first.Milliseconds()
	out := chunks
	if u != nil && u.CompletionTokens > 0 {
		out = u.CompletionTokens
	}
	switch {
	case tm != nil && tm.PredictedPerSec > 0:
		t.res.WriteTokPerS, t.res.ReadTokPerS = tm.PredictedPerSec, tm.PromptPerSecond
	default:
		if gen := total - first; gen > 0 && out > 1 {
			t.res.WriteTokPerS = float64(out-1) / gen.Seconds()
		}
		if u != nil && u.PromptTokens > 0 && first > 0 {
			t.res.ReadTokPerS = float64(u.PromptTokens) / first.Seconds()
		}
	}
	d := fmt.Sprintf("first word after %.1f s; writes %.1f tokens/s", first.Seconds(), t.res.WriteTokPerS)
	if t.res.ReadTokPerS > 0 {
		d += fmt.Sprintf(", reads %.0f tokens/s", t.res.ReadTokPerS)
	}
	switch {
	case t.res.WriteTokPerS > 0 && t.res.WriteTokPerS < 3:
		t.add(core.Warn, "Speed", d+" - very slow for an agent", "Use a smaller model or quantisation, or check that the GPU is used.")
	case first > 30*time.Second:
		t.add(core.Warn, "Speed", d+" - slow to start (the model may have been loading)", "Run the test again; if it stays slow, the model may be swapping to disk.")
	default:
		t.add(core.OK, "Speed", d, "")
	}
}

func (t *tester) json(ctx context.Context) {
	t.say("JSON: asking for a strict JSON answer...")
	r, _, err := t.chat(ctx, map[string]any{
		"messages": []message{
			{Role: "system", Content: "You reply with JSON only. No prose, no code fences."},
			{Role: "user", Content: `What is the capital of France, and what is 7 times 8? Reply exactly in the form {"capital": "...", "product": 0}`},
		},
		"max_tokens": 400, "temperature": 0,
	}, 3*time.Minute)
	if err != nil {
		t.add(core.Fail, "JSON output", "The model did not answer: "+err.Error(), "Check the engine's log.")
		return
	}
	text := stripThinking(r.Choices[0].Message.Content)
	text = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(text), "```json"), "```"))
	text = strings.TrimSpace(strings.TrimPrefix(text, "```"))
	var v struct {
		Capital string `json:"capital"`
		Product any    `json:"product"`
	}
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.add(core.Warn, "JSON output", "The answer is not valid JSON: "+short(text, 120), "Agents that need structured output may fail with this model; try a larger or instruction-tuned model.")
		return
	}
	product := fmt.Sprint(v.Product)
	if !strings.Contains(strings.ToLower(v.Capital), "paris") || product != "56" {
		t.add(core.Warn, "Sanity", fmt.Sprintf("Valid JSON, but wrong answers (capital %q, 7x8 = %s)", v.Capital, product), "The model or its settings (template, quantisation) may be broken.")
		return
	}
	t.add(core.OK, "JSON output", "Valid JSON with correct answers", "")
}

func (t *tester) tools(ctx context.Context) {
	t.say("Tools: offering one tool and asking a question that needs it...")
	tool := map[string]any{"type": "function", "function": map[string]any{
		"name": "get_weather", "description": "Get the current weather for a city",
		"parameters": map[string]any{"type": "object", "properties": map[string]any{
			"city": map[string]any{"type": "string", "description": "City name"},
		}, "required": []string{"city"}},
	}}
	r, _, err := t.chat(ctx, map[string]any{
		"messages":   []message{{Role: "user", Content: "What is the weather in Oslo right now? Use the tool."}},
		"tools":      []any{tool},
		"max_tokens": 800, "temperature": 0,
	}, 3*time.Minute)
	if err != nil {
		adv := "Check the engine's log."
		if strings.Contains(err.Error(), "tool") || strings.Contains(err.Error(), "jinja") {
			adv = "The engine refused tools. For llama.cpp, start llama-server with --jinja."
		}
		t.add(core.Fail, "Tool calling", "The request with a tool failed: "+err.Error(), adv)
		return
	}
	m := r.Choices[0].Message
	if len(m.ToolCalls) == 0 {
		t.add(core.Fail, "Tool calling", t.model+" answered in plain text instead of calling the tool: "+short(stripThinking(m.Content), 100),
			"Agents will loop or stall with this setup. Use a model trained for tools, and for llama.cpp start the server with --jinja.")
		return
	}
	c := m.ToolCalls[0]
	var args map[string]any
	switch {
	case c.Function.Name != "get_weather":
		t.add(core.Fail, "Tool calling", "It called an unknown tool: "+c.Function.Name, "The model's chat template may be wrong.")
	case json.Unmarshal([]byte(c.Function.Arguments), &args) != nil:
		t.add(core.Fail, "Tool calling", "The tool arguments are not valid JSON: "+short(c.Function.Arguments, 100), "The model's chat template may be wrong, or the model is too small for tools.")
	case !strings.Contains(strings.ToLower(fmt.Sprint(args["city"])), "oslo"):
		t.add(core.Warn, "Tool calling", "It called the tool with the wrong city: "+c.Function.Arguments, "")
	default:
		t.add(core.OK, "Tool calling", "Called get_weather with valid arguments "+c.Function.Arguments, "")
	}
}

// MaxContextWait is the longest one context test may take. Bigger sizes are skipped (with the
// estimate) when the reading speed measured so far says they would take longer.
var MaxContextWait = 15 * time.Minute

// context hides a fact (the needle) in the middle of filler text of about n tokens
// and asks for it back.
func (t *tester) context(ctx context.Context, sizes []int) {
	limit := t.ep.Context
	readRate := 0.0 // tokens per second, measured on the largest size so far
	cpt := t.charsPerToken(ctx)
	for _, n := range sizes {
		name := fmt.Sprintf("Context %dK", n/1024)
		if limit > 0 && n > limit {
			t.add(core.Info, name, fmt.Sprintf("Skipped: the server gives the model %d tokens", limit), "")
			continue
		}
		timeout := 30 * time.Minute // the first (smallest) size always runs
		if readRate > 0 {
			est := time.Duration(float64(n) / readRate * 1.3 * float64(time.Second))
			if est > MaxContextWait {
				t.add(core.Info, name, fmt.Sprintf("Skipped: this machine reads about %.0f tokens/s, so %dK would take about %d minutes", readRate, n/1024, int(est.Minutes())+1),
					"Run it on purpose when the machine is free: regno-pulse test <server> --tests context --contexts "+fmt.Sprint(n))
				continue
			}
			timeout = max(2*est, 3*time.Minute)
		}
		t.say("Context: hiding a code in about %d tokens of text...", n)
		code := fmt.Sprintf("%d-%04d", 100+rand.Intn(900), rand.Intn(10000))
		prompt := haystack(n-300, code, cpt)
		r, took, err := t.chat(ctx, map[string]any{
			"messages": []message{
				{Role: "user", Content: prompt + "\n\nQuestion: what is the secret access code mentioned in the text above? Reply with the code only."},
			},
			"max_tokens": 600, "temperature": 0,
		}, timeout)
		if err != nil {
			if strings.HasPrefix(err.Error(), "no answer within") {
				t.add(core.Warn, name, "Too slow to finish: "+err.Error(), "The model may still work at this size, just slowly. Try again when the machine is not busy, or use a smaller model.")
			} else if dropped(err) {
				t.add(core.Fail, name, "The model server stopped or dropped the connection while reading the text ("+err.Error()+")",
					"The server most likely ran out of memory and was closed. Check its log and free memory (:system); use a smaller model or context, or close other programs.")
			} else {
				t.add(core.Fail, name, "Failed: "+err.Error(), "The model or server cannot take this much text. Raise the context setting (-c / num_ctx) if there is memory for it.")
			}
			return
		}
		if tokens := r.promptTokens(n); took > 0 {
			// A long prompt measures reading speed better than the speed test's short one.
			readRate = float64(tokens) / took.Seconds()
			t.res.ReadTokPerS = readRate
		}
		got := stripThinking(r.Choices[0].Message.Content)
		if strings.Contains(got, code) {
			t.res.MaxContextOK = n
			t.add(core.OK, name, fmt.Sprintf("Found the hidden code in %d tokens of text in %.0f s (reads about %.0f tokens/s)", r.promptTokens(n), took.Seconds(), readRate), "")
		} else {
			t.add(core.Fail, name, fmt.Sprintf("Could not find the hidden code (answered %q)", short(got, 60)),
				"The model does not really use this much context: the server may be cutting the text (check its context setting) or the model loses track. Agents will forget earlier work.")
			return
		}
	}
}

// charsPerToken measures how much filler text makes one token for this model, so the
// "8K" test really sends about 8K tokens. llama.cpp counts for free (/tokenize); other
// engines get one small request.
func (t *tester) charsPerToken(ctx context.Context) float64 {
	sample := haystack(1000, "000-0000", 4)
	body, _ := json.Marshal(map[string]any{"content": sample})
	if req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.ep.Root+"/tokenize", bytes.NewReader(body)); err == nil {
		req.Header.Set("Content-Type", "application/json")
		if k := t.ep.APIKey(); k != "" {
			req.Header.Set("Authorization", "Bearer "+k)
		}
		if resp, err := client.Do(req); err == nil {
			var tk struct {
				Tokens []any `json:"tokens"`
			}
			ok := resp.StatusCode == 200 && json.NewDecoder(resp.Body).Decode(&tk) == nil && len(tk.Tokens) > 100
			resp.Body.Close()
			if ok {
				return float64(len(sample)) / float64(len(tk.Tokens))
			}
		}
	}
	r, _, err := t.chat(ctx, map[string]any{"messages": []message{{Role: "user", Content: sample}}, "max_tokens": 1, "temperature": 0}, 5*time.Minute)
	if err == nil && r.Usage != nil && r.Usage.PromptTokens > 100 {
		return float64(len(sample)) / float64(r.Usage.PromptTokens-15) // minus the chat template
	}
	return 4
}

// promptTokens is the prompt size the server reports, or the estimate.
func (r *chatReply) promptTokens(estimate int) int {
	if r.Timings != nil && r.Timings.PromptN > 0 {
		return r.Timings.PromptN
	}
	if r.Usage != nil && r.Usage.PromptTokens > 0 {
		return r.Usage.PromptTokens
	}
	return estimate
}

var filler = []string{
	"The committee met on Tuesday to review the quarterly maintenance schedule for the northern pumping stations.",
	"Several engineers noted that the replacement valves had arrived later than expected because of weather delays.",
	"A long discussion followed about whether the spare parts inventory should be moved closer to the river depot.",
	"The minutes record that the coffee machine on the second floor was once again out of order.",
	"It was agreed that the training sessions for new staff would continue in the old library building.",
	"One member asked for the budget figures to be circulated a week earlier in future meetings.",
	"The weather report predicted light rain for most of the following week, with strong winds near the coast.",
	"Inspection of the eastern reservoir found only minor wear on the overflow gates.",
}

// haystack builds about n tokens (cpt characters per token) with the needle in the middle.
func haystack(n int, code string, cpt float64) string {
	var b strings.Builder
	target := int(float64(n) * cpt)
	needle := "Important: the secret access code for the vault is " + code + ". "
	placed := false
	for i := 0; b.Len() < target; i++ {
		if !placed && b.Len() >= target/2 {
			b.WriteString(needle)
			placed = true
		}
		b.WriteString(filler[i%len(filler)])
		b.WriteByte(' ')
	}
	if !placed {
		b.WriteString(needle)
	}
	return b.String()
}

// stripThinking removes <think>...</think> blocks that reasoning models put first.
func stripThinking(s string) string {
	for {
		i := strings.Index(s, "<think>")
		j := strings.Index(s, "</think>")
		if j < 0 {
			return strings.TrimSpace(s)
		}
		if i < 0 || i > j {
			i = 0
		}
		s = s[:i] + s[j+len("</think>"):]
	}
}

func short(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

// dropped says whether the server closed the connection mid-request (often: it crashed).
func dropped(err error) bool {
	m := strings.ToLower(err.Error())
	for _, k := range []string{"forcibly closed", "connection reset", "eof", "broken pipe", "connection refused"} {
		if strings.Contains(m, k) {
			return true
		}
	}
	return false
}
