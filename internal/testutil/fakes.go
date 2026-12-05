// Package testutil has fake model servers for tests. They answer like the real engines
// (recorded shapes), without loading any model.
package testutil

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
)

// LlamaOptions shape the fake llama.cpp server.
type LlamaOptions struct {
	Loading  bool // /health answers 503
	Context  int  // n_ctx (default 32768)
	Tools    bool // answer tool requests with a proper tool call
	MaxChars int  // the needle is "forgotten" in prompts longer than this (0 = never)
	BadJSON  bool // the JSON test gets prose
	Thinking bool // replies start with <think>...</think>
}

var needleRE = regexp.MustCompile(`vault is (\d{3}-\d{4})`)

// Llama starts a fake llama-server.
func Llama(o LlamaOptions) *httptest.Server {
	if o.Context == 0 {
		o.Context = 32768
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		if o.Loading {
			w.WriteHeader(503)
			fmt.Fprint(w, `{"error":{"code":503,"message":"Loading model","type":"unavailable_error"}}`)
			return
		}
		fmt.Fprint(w, `{"status":"ok"}`)
	})
	mux.HandleFunc("/props", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"default_generation_settings":{"n_ctx":%d},"model_path":"/models/qwen3-4b-Q4_K_M.gguf","build_info":"b7000-abc"}`, o.Context)
	})
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"object":"list","data":[{"id":"qwen3-4b","object":"model","owned_by":"llamacpp","meta":{"n_ctx_train":40960,"size":2497280256}}]}`)
	})
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) { chat(w, r, o) })
	mux.HandleFunc("/tokenize", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Content string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		_ = json.NewEncoder(w).Encode(map[string]any{"tokens": make([]int, len(req.Content)/5)}) // 5 characters per token
	})
	return httptest.NewServer(mux)
}

type chatReq struct {
	Model    string `json:"model"`
	Stream   bool   `json:"stream"`
	Tools    []any  `json:"tools"`
	Messages []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	} `json:"messages"`
}

func chat(w http.ResponseWriter, r *http.Request, o LlamaOptions) {
	var req chatReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(400)
		return
	}
	prompt := ""
	for _, m := range req.Messages {
		prompt += m.Content + "\n"
	}
	think := ""
	if o.Thinking {
		think = "<think>Let me think about this.</think>"
	}
	w.Header().Set("Content-Type", "application/json")
	if req.Stream {
		w.Header().Set("Content-Type", "text/event-stream")
		fl, _ := w.(http.Flusher)
		words := strings.Fields("Old Tom kept the light burning through every storm for forty years.")
		for _, word := range words {
			b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": word + " "}}}})
			fmt.Fprintf(w, "data: %s\n\n", b)
			if fl != nil {
				fl.Flush()
			}
		}
		fmt.Fprintf(w, `data: {"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":20,"completion_tokens":%d},"timings":{"prompt_n":20,"prompt_per_second":250.5,"predicted_n":%d,"predicted_per_second":21.5}}`+"\n\n", len(words), len(words))
		fmt.Fprint(w, "data: [DONE]\n\n")
		return
	}
	msg := map[string]any{"role": "assistant", "content": ""}
	switch {
	case len(req.Tools) > 0:
		if o.Tools {
			msg["tool_calls"] = []any{map[string]any{"id": "call_1", "type": "function",
				"function": map[string]any{"name": "get_weather", "arguments": `{"city":"Oslo"}`}}}
		} else {
			msg["content"] = think + "I cannot check the weather, but Oslo is often cold."
		}
	case strings.Contains(prompt, "secret access code"):
		if m := needleRE.FindStringSubmatch(prompt); m != nil && (o.MaxChars == 0 || len(prompt) <= o.MaxChars) {
			msg["content"] = think + m[1]
		} else {
			msg["content"] = think + "I could not find a code."
		}
	case strings.Contains(prompt, "capital of France"):
		if o.BadJSON {
			msg["content"] = think + "The capital of France is Paris and 7 times 8 is 56."
		} else {
			msg["content"] = think + "```json\n{\"capital\": \"Paris\", \"product\": 56}\n```"
		}
	default:
		msg["content"] = think + "Hello."
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"index": 0, "message": msg, "finish_reason": "stop"}},
		"usage": map[string]any{"prompt_tokens": len(prompt) / 4, "completion_tokens": 10}})
}

// Ollama starts a fake Ollama server with one installed and loaded model.
func Ollama() *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/version", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"version":"0.13.0"}`) })
	mux.HandleFunc("/api/tags", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"models":[{"name":"qwen3:4b","size":2620788019,"details":{"family":"qwen3","parameter_size":"4.0B","quantization_level":"Q4_K_M"}},`+
			`{"name":"llama3.2:1b","size":1321098329,"details":{"family":"llama","parameter_size":"1.2B","quantization_level":"Q8_0"}}]}`)
	})
	mux.HandleFunc("/api/ps", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"models":[{"name":"qwen3:4b","size":4500000000,"size_vram":1500000000,"context_length":4096}]}`)
	})
	mux.HandleFunc("/v1/models", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"object":"list","data":[{"id":"qwen3:4b"},{"id":"llama3.2:1b"}]}`)
	})
	mux.HandleFunc("/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) { chat(w, r, LlamaOptions{Tools: true}) })
	return httptest.NewServer(mux)
}
