# Installing Regno Pulse

Regno Pulse is one program with nothing else to install. Pick one way:

## Linux and macOS: the install script

```sh
curl -fsSL https://github.com/johnyeboahregno/regno-pulse/releases/latest/download/install.sh | sh
```

It downloads the program for your system from the latest release, **checks it against the release's
`checksums.txt`**, and puts it in `~/.local/bin` (set `INSTALL_DIR` for another folder, and `VERSION=v0.1.0`
for a particular version).

## Windows

1. Download `regno-pulse-windows-arm64.exe` (Snapdragon and other Arm PCs) or `regno-pulse-windows-amd64.exe`
   (Intel and AMD) from [Releases](../../releases).
2. Rename it to `regno-pulse.exe` and put it in a folder on your PATH, or anywhere you like.
3. Run it in Windows Terminal: `regno-pulse`.

Not sure which one? In PowerShell, `$env:PROCESSOR_ARCHITECTURE` says `ARM64` or `AMD64`.

## By hand

Download the file for your system from [Releases](../../releases), then check it:

```sh
sha256sum -c checksums.txt --ignore-missing     # Linux
shasum -a 256 -c checksums.txt --ignore-missing # macOS
```

On macOS, a downloaded program is blocked at first; allow it with `xattr -d com.apple.quarantine regno-pulse-darwin-*`.

## From source

With Go 1.27 or newer:

```sh
go install github.com/johnyeboahregno/regno-pulse/cmd/regno-pulse@latest
```

## Checking other machines

Nothing needs installing on them, only an SSH server. See [HELP.md](HELP.md#other-machines).

If the machines are of a different kind than yours (for example your PC is Windows on Arm and the server
is Linux on Intel), Regno Pulse needs the release file for that kind. It downloads it once, checks it
against the release's checksums and keeps it in its cache. Without internet, put the file (for example
`regno-pulse-linux-amd64`) in the same folder as `regno-pulse`.

## Removing it

Delete the program. Settings are in `~/.config/regno-pulse` (Windows: `%AppData%\regno-pulse`) and
downloaded files for other machines in `~/.cache/regno-pulse` (Windows: `%LocalAppData%\regno-pulse`).
