# Adding a harness or engine

Every harness and engine is a Go package under `internal/harnesses/` or `internal/engines/` that registers
itself in `init()` and is imported (blank) by `cmd/regno-pulse/main.go`.

```go
type Plugin interface {
    ID() string
    Name() string
    Kind() core.Kind                                      // core.KindHarness or core.KindEngine
    Classify(name string, argv []string) (role string, ok bool) // is this process yours?
    Want(ctx, env *sysinfo.Env, w *plugin.Wants)          // addresses to probe (from your config)
    Discover(ctx, env, snap *core.Snapshot) []*core.Component
    Check(ctx, env, snap, c *core.Component) []core.Check
}

// Optional: things the user can run on purpose.
type ActionRunner interface {
    RunAction(ctx, env, snap, c *core.Component, id string, out io.Writer) error
}
```

## One collection

1. **Processes.** Every running process is offered to each plugin's `Classify`. Return a role (shown in `:procs`) to claim it.
2. **Want.** Read your settings and add the model server URLs they name with `w.Add(url, why, apiKey)`. Only local URLs are probed. Keys are kept out of every output.
3. **Probe.** Each address is probed once, in parallel, and identified (Ollama, llama.cpp, LM Studio, vLLM, Open WebUI or generic OpenAI). The results are in `snap.Endpoints` and `snap.Models`.
4. **Discover.** Return your component(s): name, version, settings (mask secrets with `core.Mask`), details, the endpoints you use, logs (`core.LogSource` with a `Path` or a `Command`) and actions. Put anything `Check` needs into `Component.Private`; it is never serialised.
5. **Check.** Return checks: `core.OK`, `Info`, `Warn` or `Fail`, a plain-language detail, and advice saying what to do. Look at `snap` to cross-check: is the server your config names actually answering, with the model you expect?

## Rules

- **Read-only.** Never change anything during collection. Changes belong in actions, which the user runs on purpose.
- **Quick.** Slow commands (for example `--version` on some tools) go through `hutil.Version`, which runs them once in the background and caches the answer.
- **Secrets.** Never put a key, token or password into a check, a setting, a detail or log output. Use `core.Mask` for settings and `core.Scrub` for free text.
- **Every OS.** Use `env.Path`, `env.Which`, `env.LocalAppData` and `filepath`, never hard-coded separators.
- **Tests.** Add a fixture home under `testdata/` and fake servers from `internal/testutil`.
