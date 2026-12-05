package engines

import (
	"context"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/johnyeboahregno/regno-pulse/internal/core"
	"github.com/johnyeboahregno/regno-pulse/internal/sysinfo"
	"github.com/johnyeboahregno/regno-pulse/internal/testutil"
)

func probe(t *testing.T, srv *httptest.Server) (*core.Endpoint, []core.Model) {
	t.Helper()
	env := sysinfo.New()
	ep := &core.Endpoint{Root: srv.URL}
	env.PortOwner[core.URLPort(srv.URL)] = int32(os.Getpid())
	env.Names[int32(os.Getpid())] = "test"
	return ep, Probe(context.Background(), env, ep)
}

func TestProbeLlamaReady(t *testing.T) {
	srv := testutil.Llama(testutil.LlamaOptions{Context: 65536})
	defer srv.Close()
	ep, models := probe(t, srv)
	if ep.Engine != "llamacpp" || !ep.Ready || ep.Context != 65536 {
		t.Fatalf("got engine=%q ready=%v ctx=%d state=%q", ep.Engine, ep.Ready, ep.Context, ep.State)
	}
	if len(models) != 1 || models[0].Name != "qwen3-4b" || !models[0].Loaded || models[0].FilePath == "" {
		t.Fatalf("models: %+v", models)
	}
	if ep.Version != "b7000-abc" {
		t.Errorf("version %q", ep.Version)
	}
}

func TestProbeLlamaLoading(t *testing.T) {
	srv := testutil.Llama(testutil.LlamaOptions{Loading: true})
	defer srv.Close()
	ep, _ := probe(t, srv)
	if ep.Engine != "llamacpp" || ep.Ready || ep.State != "Loading the model" {
		t.Fatalf("got engine=%q ready=%v state=%q", ep.Engine, ep.Ready, ep.State)
	}
}

func TestProbeOllama(t *testing.T) {
	srv := testutil.Ollama()
	defer srv.Close()
	ep, models := probe(t, srv)
	if ep.Engine != "ollama" || !ep.Ready || ep.Version != "0.13.0" || ep.Context != 4096 {
		t.Fatalf("got engine=%q ready=%v version=%q ctx=%d", ep.Engine, ep.Ready, ep.Version, ep.Context)
	}
	if len(models) != 2 {
		t.Fatalf("want 2 models, got %d", len(models))
	}
	var loaded *core.Model
	for i := range models {
		if models[i].Loaded {
			loaded = &models[i]
		}
	}
	if loaded == nil || loaded.Name != "qwen3:4b" || loaded.VRAM != 1500000000 || loaded.Params != "4.0B" {
		t.Fatalf("loaded model: %+v", loaded)
	}
}

func TestProbeNothingListening(t *testing.T) {
	env := sysinfo.New()
	env.WSL = false
	ep := &core.Endpoint{Root: "http://127.0.0.1:1"}
	Probe(context.Background(), env, ep)
	if ep.Ready || ep.Engine != "" {
		t.Fatalf("got %+v", ep)
	}
}

func TestProbeListenerMissedByPortScan(t *testing.T) {
	srv := testutil.Llama(testutil.LlamaOptions{})
	defer srv.Close()
	env := sysinfo.New()
	env.WSL = false // and PortOwner is empty: the scan "missed" it
	ep := &core.Endpoint{Root: srv.URL}
	Probe(context.Background(), env, ep)
	if !ep.Ready || ep.Engine != "llamacpp" {
		t.Fatalf("a listener the port scan missed must still be probed: %+v", ep)
	}
}
