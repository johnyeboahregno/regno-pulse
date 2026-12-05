# Changelog

## 0.1.0 (unreleased)

First version.

- Machine checks: memory, swap, disk, GPU and VRAM, proxy, WSL.
- Engines: Ollama, llama.cpp (including router mode), LM Studio, vLLM, any OpenAI-compatible server.
- Harnesses: Hermes (ported from Regno Hermes Doctor 2.1), Claude Code, Codex CLI, Open WebUI.
- Hermes: explains online provider errors found in errors.log (out of credit, bad key, rate limits).
- Model tests: speed, JSON output, tool calling, usable context. The context test counts tokens for
  the model being tested and skips sizes that would take too long on a slow machine, saying why.
- Text report, JSON snapshot (schema 1), logs and actions from the command line; the exit code is the
  worst result.
- Other machines over SSH with nothing installed: hosts.yaml and ~/.ssh/config, strict known_hosts
  checking (`hosts trust` to add a key after checking it), the program copied over SFTP and deleted
  afterwards, release files for other platforms downloaded once and checked against checksums.
  `--host` on every command, `fleet`, and `:hosts` / `:host` in the dashboard.
- Exit code 3 when Pulse itself cannot do what was asked.
- Releases: six programs and checksums built by GoReleaser on each version tag; `install.sh` checks
  the checksum before installing.
- Dashboard: checks, components, servers, models, tests, processes, live logs, actions and system
  views, with filters, describe pages, breadcrumbs and `:report`.
