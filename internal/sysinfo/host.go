package sysinfo

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/user"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/johnyeboahregno/regno-pulse/internal/core"
	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/load"
	"github.com/shirou/gopsutil/v4/mem"
)

// HostInfo collects facts about the machine. diskPath is the folder whose disk is checked.
func (e *Env) HostInfo(ctx context.Context, diskPath string) core.Host {
	h := core.Host{OS: runtime.GOOS, Arch: runtime.GOARCH, WSL: e.WSL, Proxy: map[string]string{}}
	if hi, err := host.InfoWithContext(ctx); err == nil {
		h.Hostname = hi.Hostname
		h.Platform = strings.TrimSpace(hi.Platform + " " + hi.PlatformVersion)
		h.Kernel = hi.KernelVersion
		h.Uptime = time.Duration(hi.Uptime) * time.Second
		if hi.KernelArch != "" {
			h.Arch = normaliseArch(hi.KernelArch)
		}
	}
	if runtime.GOOS == "windows" {
		h.Arch = windowsArch(h.Arch)
	}
	if u, err := user.Current(); err == nil {
		h.User = u.Username
	}
	h.CPU = e.cpuName(ctx)
	h.Cores, _ = cpu.CountsWithContext(ctx, true)
	if p, err := cpu.PercentWithContext(ctx, 0, false); err == nil && len(p) == 1 {
		h.CPUPercent = p[0]
	}
	if vm, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		h.RAMTotal, h.RAMFree = vm.Total, vm.Available
	}
	if sw, err := mem.SwapMemoryWithContext(ctx); err == nil {
		h.SwapTotal, h.SwapFree = sw.Total, sw.Free
	}
	if diskPath == "" || !IsDir(diskPath) {
		diskPath = e.Home
	}
	h.DiskPath = diskPath
	if du, err := disk.UsageWithContext(ctx, diskPath); err == nil {
		h.DiskTotal, h.DiskFree = du.Total, du.Free
	}
	if runtime.GOOS != "windows" {
		if l, err := load.AvgWithContext(ctx); err == nil {
			h.Load = fmt.Sprintf("%.2f %.2f %.2f", l.Load1, l.Load5, l.Load15)
		}
	}
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "all_proxy", "no_proxy"} {
		if v := os.Getenv(k); v != "" {
			h.Proxy[k] = core.Scrub(v)
		}
	}
	h.GPUs = e.gpus(ctx)
	return h
}

func normaliseArch(a string) string {
	switch strings.ToLower(a) {
	case "x86_64", "amd64", "x64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	}
	return a
}

// windowsArch reports the real processor, not the one this binary was built for
// (an x64 build runs emulated on Arm Windows).
func windowsArch(fallback string) string {
	for _, k := range []string{"PROCESSOR_ARCHITEW6432", "PROCESSOR_ARCHITECTURE"} {
		if v := strings.ToUpper(os.Getenv(k)); v != "" {
			switch v {
			case "ARM64":
				return "arm64"
			case "AMD64":
				if k == "PROCESSOR_ARCHITEW6432" {
					return "amd64"
				}
			}
		}
	}
	return normaliseArch(fallback)
}

func (e *Env) cpuName(ctx context.Context) string {
	name := ""
	if ci, err := cpu.InfoWithContext(ctx); err == nil && len(ci) > 0 {
		name = strings.TrimSpace(ci[0].ModelName)
		if name == "" || name == "0" {
			name = ""
		}
	}
	if name == "" && runtime.GOOS == "linux" {
		// Arm: /proc/cpuinfo has no model name; lscpu knows the vendor and core name.
		if out, _, err := e.Run(ctx, 3*time.Second, nil, "lscpu"); err == nil {
			var parts []string
			for _, key := range []string{"Vendor ID", "Model name"} {
				if m := regexp.MustCompile(`(?m)^\s*` + key + `\s*:\s*(.+)$`).FindStringSubmatch(out); m != nil && strings.TrimSpace(m[1]) != "-" {
					parts = append(parts, strings.TrimSpace(m[1]))
				}
			}
			name = strings.Join(parts, " ")
		}
		if name == "" {
			b, _ := os.ReadFile("/sys/firmware/devicetree/base/model")
			name = strings.Trim(string(b), "\x00 \n")
		}
	}
	if name == "" {
		name = runtime.GOARCH
	}
	return name
}

func (e *Env) gpus(ctx context.Context) []core.GPU {
	var out []core.GPU
	if nv := e.Which("nvidia-smi", `C:\Windows\System32\nvidia-smi.exe`); nv != "" {
		if s, code, err := e.Run(ctx, 5*time.Second, nil, nv, "--query-gpu=name,memory.total,memory.used,driver_version", "--format=csv,noheader,nounits"); err == nil && code == 0 {
			for _, line := range strings.Split(strings.TrimSpace(s), "\n") {
				f := strings.Split(line, ",")
				if len(f) < 4 {
					continue
				}
				tot, _ := strconv.ParseUint(strings.TrimSpace(f[1]), 10, 64)
				used, _ := strconv.ParseUint(strings.TrimSpace(f[2]), 10, 64)
				out = append(out, core.GPU{Name: strings.TrimSpace(f[0]), Vendor: "NVIDIA", VRAMTotal: tot << 20, VRAMUsed: used << 20,
					Driver: "CUDA driver " + strings.TrimSpace(f[3]), Source: "nvidia-smi"})
			}
		}
	}
	if runtime.GOOS == "linux" {
		if r := e.Which("rocm-smi"); r != "" {
			if s, code, err := e.Run(ctx, 5*time.Second, nil, r, "--showproductname", "--showmeminfo", "vram", "--json"); err == nil && code == 0 {
				var m map[string]map[string]any
				if json.Unmarshal([]byte(s), &m) == nil {
					for _, card := range m {
						g := core.GPU{Vendor: "AMD", Source: "rocm-smi", Driver: "ROCm"}
						for k, v := range card {
							vs := fmt.Sprint(v)
							switch {
							case strings.Contains(k, "Card series") || strings.Contains(k, "Card SKU") && g.Name == "":
								g.Name = vs
							case strings.Contains(k, "VRAM Total Memory"):
								g.VRAMTotal, _ = strconv.ParseUint(vs, 10, 64)
							case strings.Contains(k, "VRAM Total Used"):
								g.VRAMUsed, _ = strconv.ParseUint(vs, 10, 64)
							}
						}
						out = append(out, g)
					}
				}
			}
		}
	}
	if len(out) > 0 {
		return out
	}
	switch runtime.GOOS {
	case "windows":
		ps := `Get-CimInstance Win32_VideoController | ForEach-Object { "$($_.Name)|$($_.AdapterRAM)|$($_.DriverVersion)" }`
		if s, _, err := e.Run(ctx, 8*time.Second, nil, "powershell", "-NoProfile", "-NonInteractive", "-Command", ps); err == nil {
			for _, line := range strings.Split(strings.TrimSpace(s), "\n") {
				f := strings.Split(strings.TrimSpace(line), "|")
				if len(f) < 3 || f[0] == "" {
					continue
				}
				ram, _ := strconv.ParseUint(f[1], 10, 64) // capped at 4 GB by Windows; better than nothing
				out = append(out, core.GPU{Name: f[0], VRAMTotal: ram, Driver: "driver " + f[2], Source: "wmi"})
			}
		}
	case "darwin":
		if s, _, err := e.Run(ctx, 10*time.Second, nil, "system_profiler", "SPDisplaysDataType", "-json"); err == nil {
			var m struct {
				Displays []map[string]any `json:"SPDisplaysDataType"`
			}
			if json.Unmarshal([]byte(s), &m) == nil {
				for _, d := range m.Displays {
					g := core.GPU{Name: fmt.Sprint(d["sppci_model"]), Vendor: fmt.Sprint(d["spdisplays_vendor"]), Driver: "Metal", Source: "system_profiler"}
					out = append(out, g)
				}
			}
		}
	case "linux":
		if e.WSL && Exists("/usr/lib/wsl/lib/libd3d12.so") {
			out = append(out, core.GPU{Name: "Windows GPU (shared through WSL)", Driver: "DirectX/WSL", Source: "wsl"})
		}
	}
	return out
}
