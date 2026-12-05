# Regno Pulse

Diagnostics for local AI: **agent harnesses**, **inference engines**, **the models themselves**, and
**the machine** they run on. It comes as one program for Windows, Linux and macOS, with a keyboard-driven
dashboard in the style of K9s.

```
 Target:    local                             <enter> Describe      ____   _   _  _      ____   _____
 Host:      studio (Ubuntu 26.04, arm64)      <1-9> Views          |  _ \ | | | || |    / ___| | ____|
 Harnesses: Hermes*, Claude Code*, Codex CLI  <?> Help             | |_) || | | || |    \___ \ |  _|
 Engines:   llamacpp :8080                    <:> Command          |  __/ | |_| || |___  ___) || |___
 CPU/MEM:   12% / 41% (9.2 GB free)           </> Filter           |_|     \___/ |_____||____/ |_____|
 Rev:       v0.1.0                            <esc> Back                        r e g n o
┌────────────────────────────── Checks(local)[14] ───────────────────────────────┐
│ LEVEL COMPONENT    CHECK                 DETAIL                                │
│ WARN  Hermes       Hermes context window The server gives 8192 tokens; Hermes… │
│ OK    llama.cpp    llama.cpp             llama.cpp at http://127.0.0.1:8080 i… │
│ OK    Claude Code  Claude Code program   2.1.337                               │
```

## What it checks

| Area | What |
|---|---|
| **Machine** | OS and architecture, processor, RAM and swap, disk, GPU and VRAM (NVIDIA, AMD, Apple, Windows/WSL), proxy settings that catch `127.0.0.1` |
| **Engines** | Ollama, llama.cpp, LM Studio, vLLM and any OpenAI-compatible server: running or loading, which model is loaded, context size, model only partly in GPU memory, engines competing for memory, ports held by something else |
| **Harnesses** | **Hermes** (everything Regno Hermes Doctor checks), **Claude Code** (install, settings, sign-in, MCP server commands, a local `ANTHROPIC_BASE_URL`), **Codex CLI** (config.toml, provider and model, sign-in, MCP), **Open WebUI** (process or Docker container, engine behind it). Each harness is checked against the engine it is set to use. |
| **Models** | Tests you run on purpose: **speed** (first word, tokens per second), **JSON output**, **tool calling** (what agents need), and **usable context** (a code hidden in 8K, 32K and 64K tokens of text, to see if the model really uses its context) |
| **Logs** | Every log it finds (files, `journalctl`, `docker logs`), live and coloured, with a "problems only" switch |

API keys, tokens and passwords are hidden everywhere: on screen, in reports and in logs.

## Install

Download the file for your system from [Releases](../../releases), or build it:

```sh
go install github.com/johnyeboahregno/regno-pulse/cmd/regno-pulse@latest
```

## Use

```sh
regno-pulse                      # the dashboard
regno-pulse report               # a text report to paste into a message
regno-pulse json                 # everything as JSON
regno-pulse logs                 # list logs; "regno-pulse logs errors.log --lines 50" prints one
regno-pulse action hermes:doctor # run an action ("regno-pulse action" lists them)
regno-pulse test http://127.0.0.1:8080             # every model test
regno-pulse test http://127.0.0.1:11434 --model qwen3:4b --tests speed,tools
```

The exit code of `report`, `json` and `test` is the worst result: 0 fine, 1 warning, 2 problem, so it can run from cron or CI.

### Dashboard keys

| Key | |
|---|---|
| `:checks` `:components` `:servers` `:models` `:tests` `:procs` `:logs` `:actions` `:system` (or `1`–`9`) | Views |
| `enter` | Open or describe |
| `/` | Filter (regular expression); `esc` clears |
| `esc` | Back |
| `t` / `s` on a server or model | Run every model test / the speed test |
| `l` / `a` / `c` on a component | Its logs / actions / checks |
| `p` `s` `w` `+` `-` in a log | Pause, problems only, wrap, more/fewer lines |
| `:report` | Save a report to your home folder and copy it |
| `:hermes <folder>` | Use this Hermes folder (remembered) |
| `ctrl-r` | Refresh now (it refreshes every 5 seconds anyway) |

## Adding a harness or engine

Each one is a small Go package that implements `plugin.Plugin`. See [PLUGINS.md](PLUGINS.md).

## Licence

MIT
