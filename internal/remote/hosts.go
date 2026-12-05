// Package remote diagnoses other machines over SSH with nothing installed on them: it copies
// Regno Pulse to a temporary folder there, runs it, reads the result and deletes it again.
package remote

import (
	"fmt"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/kevinburke/ssh_config"
	"gopkg.in/yaml.v3"
)

// Host is a machine to reach over SSH.
type Host struct {
	Name    string `yaml:"name"`
	Address string `yaml:"address"`          // host name or IP, optionally host:port
	User    string `yaml:"user,omitempty"`   // default: your user name
	Port    int    `yaml:"port,omitempty"`   // default: 22
	Key     string `yaml:"key,omitempty"`    // private key file; default: ssh-agent, then ~/.ssh/id_*
	Hermes  string `yaml:"hermes,omitempty"` // Hermes folder on that machine, if it is not found by itself
	Source  string `yaml:"-"`                // where the entry came from
}

// Addr is host:port.
func (h Host) Addr() string {
	host, port := h.Address, h.Port
	if hh, pp, err := net.SplitHostPort(h.Address); err == nil {
		host = hh
		if port == 0 {
			port, _ = strconv.Atoi(pp)
		}
	}
	if port == 0 {
		port = 22
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

// Login is the user name used.
func (h Host) Login() string {
	if h.User != "" {
		return h.User
	}
	if u, err := user.Current(); err == nil {
		name := u.Username
		if i := strings.LastIndexAny(name, `\/`); i >= 0 { // Windows: DOMAIN\user
			name = name[i+1:]
		}
		return name
	}
	return os.Getenv("USER")
}

type hostsFile struct {
	Hosts []Host `yaml:"hosts"`
}

// HostsPath is the hosts list: ~/.config/regno-pulse/hosts.yaml on Linux and macOS,
// %AppData%\regno-pulse\hosts.yaml on Windows.
func HostsPath() string {
	d, err := os.UserConfigDir()
	if err != nil {
		d = filepath.Join(home(), ".config")
	}
	return filepath.Join(d, "regno-pulse", "hosts.yaml")
}

// ExampleHosts is written to explain the format when there is no file yet.
const ExampleHosts = `# Machines Regno Pulse can check over SSH. Nothing is installed on them: Pulse copies
# itself to a temporary folder, runs, and deletes itself again.
# Host entries in ~/.ssh/config are used too, so you may not need this file at all.
hosts:
  # - name: studio            # the name you use: regno-pulse report --host studio
  #   address: 192.168.1.20   # host name or IP (host:port for another port)
  #   user: john              # default: your user name
  #   key: ~/.ssh/id_ed25519  # default: ssh-agent, then ~/.ssh/id_ed25519, id_ecdsa, id_rsa
  #   hermes: /home/john/.hermes   # only if Hermes is not found by itself
`

// LoadHosts reads hosts.yaml and the Host entries of ~/.ssh/config (without wildcards).
func LoadHosts() ([]Host, error) {
	var out []Host
	seen := map[string]bool{}
	if b, err := os.ReadFile(HostsPath()); err == nil {
		var f hostsFile
		if err := yaml.Unmarshal(b, &f); err != nil {
			return nil, fmt.Errorf("%s: %v", HostsPath(), err)
		}
		for _, h := range f.Hosts {
			if h.Name == "" {
				h.Name = h.Address
			}
			if h.Address == "" {
				h.Address = h.Name
			}
			h.Key = expand(h.Key)
			h.Hermes = strings.TrimSpace(h.Hermes)
			h.Source = "hosts.yaml"
			if !seen[h.Name] {
				seen[h.Name] = true
				out = append(out, h)
			}
		}
	}
	for _, h := range sshConfigHosts() {
		if !seen[h.Name] {
			seen[h.Name] = true
			out = append(out, h)
		}
	}
	return out, nil
}

// FindHost returns the host with this name; an unknown name is used as an address.
func FindHost(name string) Host {
	hosts, _ := LoadHosts()
	for _, h := range hosts {
		if h.Name == name {
			return h
		}
	}
	h := Host{Name: name, Address: name, Source: "command line"}
	if i := strings.Index(name, "@"); i > 0 {
		h.User, h.Address, h.Name = name[:i], name[i+1:], name
	}
	return h
}

func sshConfigHosts() []Host {
	f, err := os.Open(filepath.Join(home(), ".ssh", "config"))
	if err != nil {
		return nil
	}
	defer f.Close()
	cfg, err := ssh_config.Decode(f)
	if err != nil {
		return nil
	}
	var out []Host
	for _, block := range cfg.Hosts {
		for _, pat := range block.Patterns {
			name := pat.String()
			if strings.ContainsAny(name, "*?!") || name == "" {
				continue
			}
			get := func(k string) string { v, _ := cfg.Get(name, k); return v }
			h := Host{Name: name, Address: name, User: get("User"), Key: expand(get("IdentityFile")), Source: "~/.ssh/config"}
			if hn := get("HostName"); hn != "" {
				h.Address = hn
			}
			if p, err := strconv.Atoi(get("Port")); err == nil && p != 22 {
				h.Port = p
			}
			out = append(out, h)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func home() string {
	h, _ := os.UserHomeDir()
	return h
}

func expand(p string) string {
	p = strings.Trim(strings.TrimSpace(p), `"`)
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		return filepath.Join(home(), p[1:])
	}
	return p
}
