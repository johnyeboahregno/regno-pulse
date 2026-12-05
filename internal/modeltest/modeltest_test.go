package modeltest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/johnyeboahregno/regno-pulse/internal/core"
	"github.com/johnyeboahregno/regno-pulse/internal/sysinfo"
	"github.com/johnyeboahregno/regno-pulse/internal/testutil"
)

func run(t *testing.T, o testutil.LlamaOptions, req Request) *Result {
	t.Helper()
	srv := testutil.Llama(o)
	defer srv.Close()
	ctx := o.Context
	if ctx == 0 {
		ctx = 32768
	}
	ep := &core.Endpoint{Root: srv.URL, Engine: "llamacpp", Ready: true, Context: ctx, Loaded: []string{"qwen3-4b"}}
	req.Endpoint = srv.URL
	var out strings.Builder
	res, err := Run(context.Background(), sysinfo.New(), ep, req, &out)
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, out.String())
	}
	return res
}

func check(t *testing.T, r *Result, name string) core.Check {
	t.Helper()
	for _, c := range r.Checks {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no check %q in %+v", name, r.Checks)
	return core.Check{}
}

func TestHealthyModel(t *testing.T) {
	r := run(t, testutil.LlamaOptions{Tools: true, Context: 65536}, Request{})
	if r.Worst() != core.OK {
		t.Fatalf("want OK, got %s: %+v", r.Worst(), r.Checks)
	}
	s := run(t, testutil.LlamaOptions{}, Request{Tests: []string{Speed}})
	if s.WriteTokPerS != 21.5 || s.ReadTokPerS != 250.5 || s.FirstTokenMS < 0 {
		t.Errorf("speed from llama.cpp timings: write %.1f read %.1f", s.WriteTokPerS, s.ReadTokPerS)
	}
	if r.MaxContextOK != 65536 {
		t.Errorf("max context %d", r.MaxContextOK)
	}
}

func TestNoToolCalling(t *testing.T) {
	r := run(t, testutil.LlamaOptions{Tools: false}, Request{Tests: []string{Tools}})
	if c := check(t, r, "Tool calling"); c.Level != core.Fail || !strings.Contains(c.Detail, "plain text") {
		t.Fatalf("got %+v", c)
	}
}

func TestContextForgotten(t *testing.T) {
	// The server says 32K but forgets anything past ~60K characters (~12K tokens at 5 chars each).
	r := run(t, testutil.LlamaOptions{Tools: true, MaxChars: 60000}, Request{Tests: []string{Context}, Contexts: []int{8192, 32768}})
	if c := check(t, r, "Context 8K"); c.Level != core.OK {
		t.Errorf("8K: %+v", c)
	}
	if c := check(t, r, "Context 32K"); c.Level != core.Fail {
		t.Errorf("32K: %+v", c)
	}
	if r.MaxContextOK != 8192 {
		t.Errorf("max context %d", r.MaxContextOK)
	}
}

func TestContextSkippedAboveServerLimit(t *testing.T) {
	r := run(t, testutil.LlamaOptions{Tools: true, Context: 8192}, Request{Tests: []string{Context}, Contexts: []int{8192, 65536}})
	if c := check(t, r, "Context 64K"); c.Level != core.Info {
		t.Errorf("64K should be skipped: %+v", c)
	}
}

func TestBadJSONAndThinking(t *testing.T) {
	r := run(t, testutil.LlamaOptions{BadJSON: true, Thinking: true}, Request{Tests: []string{JSON}})
	if c := check(t, r, "JSON output"); c.Level != core.Warn {
		t.Fatalf("got %+v", c)
	}
	r = run(t, testutil.LlamaOptions{Thinking: true}, Request{Tests: []string{JSON}})
	if c := check(t, r, "JSON output"); c.Level != core.OK {
		t.Fatalf("thinking + fenced JSON should pass: %+v", c)
	}
}

func TestStripThinking(t *testing.T) {
	for in, want := range map[string]string{
		"<think>x</think>answer":             "answer",
		"answer":                             "answer",
		"x</think> answer":                   "answer",
		"<think>a</think>b<think>c</think>d": "bd",
	} {
		if got := stripThinking(in); got != want {
			t.Errorf("stripThinking(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHaystackHasNeedleInMiddle(t *testing.T) {
	h := haystack(8000, "123-4567", 4)
	i := strings.Index(h, "123-4567")
	if i < len(h)/3 || i > 2*len(h)/3 {
		t.Fatalf("needle at %d of %d", i, len(h))
	}
}

func TestContextSkippedWhenTooSlow(t *testing.T) {
	old := MaxContextWait
	MaxContextWait = time.Nanosecond * 1 // any measured speed makes 32K "too long"
	defer func() { MaxContextWait = old }()
	r := run(t, testutil.LlamaOptions{Tools: true}, Request{Tests: []string{Context}, Contexts: []int{8192, 32768}})
	if c := check(t, r, "Context 32K"); c.Level != core.Info || !strings.Contains(c.Detail, "would take") {
		t.Fatalf("got %+v", c)
	}
}

func TestCharsPerTokenFromTokenize(t *testing.T) {
	srv := testutil.Llama(testutil.LlamaOptions{})
	defer srv.Close()
	tt := &tester{ep: &core.Endpoint{Root: srv.URL}, model: "qwen3-4b", res: &Result{}}
	if c := tt.charsPerToken(context.Background()); c < 4.9 || c > 5.1 {
		t.Fatalf("chars per token %.2f, want 5 (the fake's /tokenize)", c)
	}
}
