# Regno Pulse help

- [The dashboard](#the-dashboard)
- [Reading the results](#reading-the-results)
- [Model tests](#model-tests)
- [Other machines](#other-machines)
- [Command line and automation](#command-line-and-automation)
- [Privacy](#privacy)
- [Troubleshooting](#troubleshooting)

## The dashboard

Run `regno-pulse`. The top shows the machine, the harnesses found (`*` = running), the model servers that
answer, CPU and memory. The bottom shows where you are (`<checks> <describe>`) and the verdict: the worst
thing found, or "Everything checked looks fine".

| Type | To see |
|---|---|
| `:checks` or `1` | Every check, worst first. Enter shows what was found and **what to do**. |
| `:components` or `2` | Harnesses and engines found, their version and state. `c` its checks, `l` its logs, `a` its actions. |
| `:servers` or `3` | Model server addresses: which engine answers, the loaded model, its context, who owns the port. |
| `:models` or `4` | Every model the engines have, with size, context, and test results. |
| `:tests` or `5` | Model test results. |
| `:procs` or `6` | Running AI-related programs, with memory, CPU and ports. |
| `:logs` or `7` | Every log found. Enter opens it live. |
| `:actions` or `8` | Things to run on purpose, such as `hermes doctor`. |
| `:system` or `9` | Processor, memory, disk, GPU, proxy. |
| `:hosts` | Every machine: this one and those you set up. |
| `:host <name>` | Make another machine the one all views show. |
| `:report` | Save a text report to your home folder and copy it to the clipboard. |
| `:hermes <folder>` | Use this Hermes folder; it is remembered. |

Tab completes a command. `/` filters any list or text (a regular expression; `esc` clears it). `esc` goes back.
`ctrl-r` refreshes at once; otherwise it refreshes every 5 seconds (20 for other machines). `?` shows the keys.

In a log: `p` pause, `s` problems only (errors and warnings), `w` wrap long lines, `+`/`-` more or fewer lines,
`g`/`G` top or bottom (the bottom follows new lines).

## Reading the results

| Level | Means |
|---|---|
| **FAIL** | Something is broken and will stop the harness or model working. |
| **WARN** | It works, but badly or soon won't (small context, low memory, model partly on the CPU, slow). |
| **INFO** | Worth knowing, nothing wrong (for example, nothing is running right now). |
| **OK** | Checked and fine. |

Each check says what was found and what to do. Cross-checks matter most: a harness can look fine and an
engine can look fine, but the harness may point at a port where nothing answers, or at a model the engine
does not have.

## Model tests

On `:servers` or `:models`, press `t` for every test or `s` for the speed test. From the command line:
`regno-pulse test http://127.0.0.1:8080`. Tests send real requests: they load the model and use the machine
for a while (minutes on a slow machine), so they only run when you ask.

| Test | Checks | Why it matters |
|---|---|---|
| Speed | Time to the first word; reading and writing speed | Under ~3 tokens/s an agent feels stuck |
| JSON output | A strict JSON answer with two known facts | Harnesses parse structured replies |
| Tool calling | One tool offered; a valid tool call must come back | The most common reason agents loop or stall. For llama.cpp, `--jinja` is needed |
| Usable context | A code hidden in the middle of 8K, 32K and 64K tokens of text | A model can claim a large context and still lose track; agents then forget earlier work |

The context test counts tokens for the model being tested. Sizes above the server's context are skipped, and
so are sizes that would take more than 15 minutes at the reading speed measured; the check says so, with the
command to run it on purpose later. If the server drops the connection mid-test, it most likely ran out of memory.

## Other machines

Regno Pulse checks other machines over SSH, **with nothing installed on them**. It copies itself to a temporary
folder there, runs, reads the result and deletes the folder again. It never uses `sudo`.

**1. List the machines.** Host entries in `~/.ssh/config` are used as they are:

```
Host studio
  HostName 192.168.1.20
  User john
```

Or run `regno-pulse hosts init` and edit the file it creates (`~/.config/regno-pulse/hosts.yaml`;
Windows `%AppData%\regno-pulse\hosts.yaml`):

```yaml
hosts:
  - name: studio
    address: 192.168.1.20      # host:port for another port
    user: john
    key: ~/.ssh/id_ed25519     # default: ssh-agent, then ~/.ssh/id_ed25519, id_ecdsa, id_rsa
    hermes: /home/john/.hermes # only if Hermes is not found by itself
```

`regno-pulse hosts` lists what it found.

**2. Trust each machine once.** Host keys are checked strictly against `~/.ssh/known_hosts`, the same file
`ssh` uses. An unknown machine is refused and its key fingerprint shown. If you have connected with `ssh`
before, it is already trusted. Otherwise:

```sh
regno-pulse hosts trust studio
```

shows the fingerprint and how to check it on that machine, and adds it only after you type `yes`. If a known
machine's key changes, Pulse refuses to connect and says so: that can mean someone is intercepting the
connection. If the machine was simply reinstalled, remove its old line from `known_hosts`.

**3. Use it.**

```sh
regno-pulse report --host studio
regno-pulse --host studio            # the dashboard, showing studio
regno-pulse fleet                    # every machine, one line each
```

In the dashboard, `:hosts` lists every machine with its result. Enter (or `:host studio`) switches all views to it.

**Keys with a passphrase** need ssh-agent (`ssh-add`). On Windows, ssh-agent is not used yet: give a key
without a passphrase in `hosts.yaml`, or run Pulse from WSL.

**Windows machines** need OpenSSH Server. In an administrator PowerShell:

```powershell
Add-WindowsCapability -Online -Name OpenSSH.Server~~~~0.0.1.0
Start-Service sshd
Set-Service -Name sshd -StartupType Automatic
```

Pulse expects the default shell (cmd). For an administrator account, the public key goes in
`C:\ProgramData\ssh\administrators_authorized_keys`, not in the user's `.ssh` folder.

**Different kinds of machine.** If the other machine has a different system or processor than yours, Pulse
needs the release file for it: see [INSTALL.md](INSTALL.md#checking-other-machines).

## Command line and automation

```sh
regno-pulse report                   # text report
regno-pulse json                     # everything as JSON (stable schema; "schema": 1)
regno-pulse logs                     # list logs
regno-pulse logs errors.log --lines 50
regno-pulse action                   # list actions; regno-pulse action hermes:doctor runs one
regno-pulse test <server> --model qwen3:4b --tests speed,tools --contexts 8192
regno-pulse test <server> --json     # progress on stderr, result as JSON on stdout
regno-pulse fleet --json
```

All of them take `--host <name>`. Exit codes: `0` fine or info, `1` warning, `2` problem, `3` Regno Pulse could
not do what was asked (for example the machine could not be reached). For a nightly check:

```sh
regno-pulse fleet > /tmp/pulse.txt || mail -s "Regno Pulse: something needs a look" me@example.com < /tmp/pulse.txt
```

## Privacy

- API keys, tokens and passwords are hidden everywhere: on screen, in reports, in JSON and in log lines.
  Settings whose name says they are secret show `**** (hidden)`.
- Sign-in is checked by whether credentials exist, never by reading them.
- On other machines, secrets are hidden there, before anything is sent back.
- Reports do contain folder paths, model names, host names and log lines. Read one before posting it publicly.

## Troubleshooting

| You see | Do |
|---|---|
| `is not a known host` | `regno-pulse hosts trust <name>` (check the fingerprint). |
| `SSH login ... failed` | Check `user:` and `key:`; try `ssh user@address` by hand. Keys with a passphrase need ssh-agent. |
| `this is a development build, so there is no release file` | You built Pulse yourself and the other machine is a different kind: build for it (`GOOS=linux GOARCH=amd64 go build ./cmd/regno-pulse`) and put the file, named `regno-pulse-linux-amd64`, next to `regno-pulse`. |
| A harness says its model server is not answering | Start the engine, or check the port in the harness's settings (`:components`, Enter). |
| A model server is "Loading the model" for a long time | Not enough memory: see `:system`. |
| Version says "checking version..." | The program is slow to answer `--version`; it fills in at the next refresh. |
