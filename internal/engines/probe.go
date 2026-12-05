// Package engines knows the inference engines: Ollama, llama.cpp, LM Studio, vLLM, and any
// OpenAI-compatible server. Probe recognises what answers at an address.
package engines

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/johnyeboahregno/regno-pulse/internal/core"
	"github.com/johnyeboahregno/regno-pulse/internal/sysinfo"
)

const quick = 1500 * time.Millisecond

// ProbeAll probes endpoints in parallel and returns the models they report.
func ProbeAll(ctx context.Context, env *sysinfo.Env, eps []*core.Endpoint) []core.Model {
	var wg sync.WaitGroup
	var mu sync.Mutex
	var models []core.Model
	for _, ep := range eps {
		wg.Add(1)
		go func(ep *core.Endpoint) {
			defer wg.Done()
			m := Probe(ctx, env, ep)
			mu.Lock()
			models = append(models, m...)
			mu.Unlock()
		}(ep)
	}
	wg.Wait()
	return models
}

// Probe fills in what answers at ep and returns its models.
func Probe(ctx context.Context, env *sysinfo.Env, ep *core.Endpoint) []core.Model {
	port := core.URLPort(ep.Root)
	owner, pid, listening := env.PortOwnerName(port)
	ep.Owner, ep.OwnerPID = owner, pid
	if !listening && !env.WSL && !canConnect(ep.Root, port) {
		// Nothing listens: say so at once instead of waiting for HTTP to time out. The port list
		// can miss listeners (Windows), so a quick connect confirms it first. (In WSL, programs
		// on Windows answer on 127.0.0.1 without showing up here, so WSL always probes.)
		ep.State = fmt.Sprintf("Not running (nothing listening on port %d)", port)
		return nil
	}
	key := ep.APIKey()
	get := func(path string) sysinfo.HTTPResult { return env.HTTP(ctx, ep.Root+path, key, quick, nil) }

	// Open WebUI first: it also answers /api/version and /health like the engines do.
	var cfg map[string]any
	if get("/api/config").JSON(&cfg) {
		if name, _ := cfg["name"].(string); strings.Contains(strings.ToLower(name), "open webui") {
			ep.Engine, ep.Ready, ep.State = "openwebui", true, "Running"
			var v struct{ Version string }
			if get("/api/version").JSON(&v) {
				ep.Version = v.Version
			}
			return nil
		}
	}
	// Ollama
	var ov struct{ Version string }
	if get("/api/version").JSON(&ov) && ov.Version != "" {
		return probeOllama(ctx, env, ep, ov.Version, get)
	}
	// LM Studio (its REST API knows which models are loaded and their context)
	var lm struct {
		Data []struct {
			ID, Type, State, Arch, Quantization string
			MaxContextLength                    int `json:"max_context_length"`
			LoadedContextLength                 int `json:"loaded_context_length"`
		}
	}
	if get("/api/v0/models").JSON(&lm) && lm.Data != nil {
		ep.Engine, ep.Ready, ep.State = "lmstudio", true, "Running"
		var models []core.Model
		for _, m := range lm.Data {
			if m.Type == "embeddings" {
				continue
			}
			mm := core.Model{Name: m.ID, Engine: "lmstudio", Endpoint: ep.Root, Loaded: m.State == "loaded", Quant: m.Quantization, Family: m.Arch}
			mm.Context = m.LoadedContextLength
			if mm.Loaded {
				ep.Loaded = append(ep.Loaded, m.ID)
				if ep.Context == 0 {
					ep.Context = mm.Context
				}
			}
			models = append(models, mm)
		}
		return models
	}
	// llama.cpp and vLLM both answer /health; vLLM has /version, llama.cpp has /props.
	health := get("/health")
	if health.Status == 0 {
		ep.State = "Not running (" + health.Err + ")"
		if listening {
			ep.State = "Port used by " + owner + ", but it does not answer"
		}
		return nil
	}
	var vv struct{ Version string }
	if get("/version").JSON(&vv) && vv.Version != "" {
		return probeVLLM(ctx, env, ep, vv.Version, health, get)
	}
	var props struct {
		DefaultGenerationSettings struct {
			NCtx int `json:"n_ctx"`
		} `json:"default_generation_settings"`
		ModelPath string `json:"model_path"`
		BuildInfo string `json:"build_info"`
	}
	hasProps := get("/props").JSON(&props)
	if hasProps || health.Status == 503 || strings.Contains(string(health.Body), `"status"`) {
		return probeLlama(ctx, env, ep, health, props.DefaultGenerationSettings.NCtx, props.ModelPath, props.BuildInfo, get)
	}
	// Anything else that speaks the OpenAI API.
	var om openAIModels
	if r := get("/v1/models"); r.JSON(&om) {
		ep.Engine, ep.Ready, ep.State = "openai", true, "Running"
		var models []core.Model
		for _, m := range om.Data {
			ep.Loaded = append(ep.Loaded, m.ID)
			models = append(models, core.Model{Name: m.ID, Engine: "openai", Endpoint: ep.Root, Loaded: true})
		}
		return models
	} else if r.Status == 401 {
		ep.Engine, ep.State, ep.NeedsKey = "openai", "Answers, but wants an API key this tool does not have", true
		return nil
	}
	ep.State = fmt.Sprintf("Answered HTTP %d, but is not a model server", health.Status)
	return nil
}

// canConnect tries a TCP connection to the URL's host and port.
func canConnect(root string, port uint32) bool {
	u, err := url.Parse(root)
	if err != nil {
		return false
	}
	c, err := net.DialTimeout("tcp", net.JoinHostPort(u.Hostname(), fmt.Sprint(port)), 400*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

type openAIModels struct {
	Data []struct {
		ID      string `json:"id"`
		OwnedBy string `json:"owned_by"`
		Status  *struct {
			Value string `json:"value"`
		} `json:"status"`
		Meta *struct {
			NCtx      int   `json:"n_ctx"`
			NCtxTrain int   `json:"n_ctx_train"`
			Size      int64 `json:"size"`
		} `json:"meta"`
		MaxModelLen int `json:"max_model_len"`
	} `json:"data"`
}

func probeOllama(ctx context.Context, env *sysinfo.Env, ep *core.Endpoint, version string, get func(string) sysinfo.HTTPResult) []core.Model {
	ep.Engine, ep.Version, ep.Ready, ep.State = "ollama", version, true, "Running"
	var tags struct {
		Models []struct {
			Name    string
			Size    int64
			Details struct {
				Family            string
				ParameterSize     string `json:"parameter_size"`
				QuantizationLevel string `json:"quantization_level"`
			}
		}
	}
	var ps struct {
		Models []struct {
			Name          string
			Size          int64
			SizeVRAM      int64 `json:"size_vram"`
			ContextLength int   `json:"context_length"`
		}
	}
	get("/api/tags").JSON(&tags)
	get("/api/ps").JSON(&ps)
	loaded := map[string]int{}
	for i, m := range ps.Models {
		loaded[m.Name] = i
		ep.Loaded = append(ep.Loaded, m.Name)
		if ep.Context == 0 {
			ep.Context = m.ContextLength
		}
	}
	var models []core.Model
	for _, t := range tags.Models {
		m := core.Model{Name: t.Name, Engine: "ollama", Endpoint: ep.Root, Size: t.Size, Family: t.Details.Family,
			Params: t.Details.ParameterSize, Quant: t.Details.QuantizationLevel}
		if i, ok := loaded[t.Name]; ok {
			m.Loaded, m.Size, m.VRAM, m.Context = true, ps.Models[i].Size, ps.Models[i].SizeVRAM, ps.Models[i].ContextLength
		}
		models = append(models, m)
	}
	ep.Detail = fmt.Sprintf("%d model(s) installed, %d loaded", len(tags.Models), len(ps.Models))
	return models
}

func probeLlama(ctx context.Context, env *sysinfo.Env, ep *core.Endpoint, health sysinfo.HTTPResult, nctx int, path, build string,
	get func(string) sysinfo.HTTPResult) []core.Model {
	ep.Engine = "llamacpp"
	switch health.Status {
	case 200:
		ep.State, ep.Ready = "Ready", true
	case 503:
		ep.State = "Loading the model"
	case 401:
		ep.State, ep.NeedsKey = "Answers, but wants an API key this tool does not have", true
	default:
		ep.State = fmt.Sprintf("Answered HTTP %d", health.Status)
	}
	ep.Version = build
	ep.Context = nctx
	var om openAIModels
	r := get("/v1/models")
	if r.Status == 401 {
		ep.NeedsKey = true
	}
	var models []core.Model
	if r.JSON(&om) {
		for _, m := range om.Data {
			st := ""
			if m.Status != nil {
				st = m.Status.Value
			}
			mm := core.Model{Name: m.ID, Engine: "llamacpp", Endpoint: ep.Root, Loaded: st == "" || st == "loaded"}
			if m.Meta != nil {
				mm.Size = m.Meta.Size
				if ep.Context == 0 && m.Meta.NCtx > 0 {
					ep.Context = m.Meta.NCtx
				}
			}
			if mm.Loaded {
				ep.Loaded = append(ep.Loaded, m.ID)
			}
			models = append(models, mm)
		}
	}
	if ep.Context == 0 && len(ep.Loaded) > 0 {
		// Router mode: props per model.
		var p struct {
			DefaultGenerationSettings struct {
				NCtx int `json:"n_ctx"`
			} `json:"default_generation_settings"`
			ModelPath string `json:"model_path"`
		}
		if get("/props?model=" + url.QueryEscape(ep.Loaded[0]) + "&autoload=false").JSON(&p) {
			ep.Context, path = p.DefaultGenerationSettings.NCtx, p.ModelPath
		}
	}
	for i := range models {
		models[i].Context = ep.Context
		if path != "" && models[i].Loaded {
			models[i].FilePath = path
		}
	}
	if path != "" {
		ep.Detail = "model file: " + path
	}
	return models
}

func probeVLLM(ctx context.Context, env *sysinfo.Env, ep *core.Endpoint, version string, health sysinfo.HTTPResult, get func(string) sysinfo.HTTPResult) []core.Model {
	ep.Engine, ep.Version = "vllm", version
	if health.Status == 200 {
		ep.State, ep.Ready = "Ready", true
	} else {
		ep.State = fmt.Sprintf("Answered HTTP %d", health.Status)
	}
	var om openAIModels
	var models []core.Model
	if get("/v1/models").JSON(&om) {
		for _, m := range om.Data {
			ep.Loaded = append(ep.Loaded, m.ID)
			if ep.Context == 0 {
				ep.Context = m.MaxModelLen
			}
			models = append(models, core.Model{Name: m.ID, Engine: "vllm", Endpoint: ep.Root, Loaded: true, Context: m.MaxModelLen})
		}
	}
	if r := get("/metrics"); r.Status == 200 {
		for _, line := range strings.Split(string(r.Body), "\n") {
			if (strings.HasPrefix(line, "vllm:kv_cache_usage_perc") || strings.HasPrefix(line, "vllm:gpu_cache_usage_perc")) && strings.Contains(line, " ") {
				f := strings.Fields(line)
				var v float64
				fmt.Sscan(f[len(f)-1], &v)
				ep.Detail = fmt.Sprintf("KV cache %.0f%% used", v*100)
				break
			}
		}
	}
	return models
}
