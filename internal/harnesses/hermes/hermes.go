// Package hermes knows Hermes Agent (Nous Research): its settings folder, model server,
// logs and its own checks. It is the logic of Regno Hermes Doctor.
package hermes

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/johnyeboahregno/regno-pulse/internal/core"
	"github.com/johnyeboahregno/regno-pulse/internal/engines"
	"github.com/johnyeboahregno/regno-pulse/internal/harnesses/hutil"
	"github.com/johnyeboahregno/regno-pulse/internal/plugin"
	"github.com/johnyeboahregno/regno-pulse/internal/sysinfo"
	"gopkg.in/yaml.v3"
)

const id = "hermes"

type hermes struct{}

func init() { plugin.Register(hermes{}) }

func (hermes) ID() string      { return id }
func (hermes) Name() string    { return "Hermes" }
func (hermes) Kind() core.Kind { return core.KindHarness }

func (hermes) Classify(name string, argv []string) (string, bool) {
	j := strings.Join(argv, " ")
	if strings.Contains(strings.ToLower(j), "regno-pulse") || strings.Contains(strings.ToLower(j), "hermes-doctor") {
		return "", false
	}
	base0 := ""
	if len(argv) > 0 {
		base0 = strings.ToLower(strings.TrimSuffix(filepath.Base(argv[0]), ".exe"))
	}
	isHermes := base0 == "hermes" || base0 == "hermes-agent" || strings.Contains(j, "hermes_cli") || strings.Contains(j, "hermes-agent"+string(filepath.Separator)) ||
		strings.Contains(j, "/hermes-agent/") || strings.EqualFold(strings.TrimSuffix(name, ".exe"), "hermes")
	if !isHermes && len(argv) > 1 {
		for _, a := range argv[1:min(3, len(argv))] {
			if b := strings.ToLower(strings.TrimSuffix(filepath.Base(a), ".exe")); b == "hermes" || b == "hermes-agent" {
				isHermes = true
			}
		}
	}
	if !isHermes {
		return "", false
	}
	if strings.Contains(j, "gateway") {
		return "Hermes gateway", true
	}
	return "Hermes", true
}

// install is what Want finds and Discover/Check use.
type install struct {
	Root, InstallRoot string // settings folder, and the folder picked (they differ for kits)
	Config            string
	ConfigOK          bool
	ConfigErr         string
	Model             map[string]string
	Runtime           map[string]string
	ServerJSON        map[string]any
	Exe               string
}

// Resolve finds the folder with config.yaml inside a folder someone picked.
func Resolve(folder string) (root, installRoot string) {
	folder, _ = filepath.Abs(folder)
	for _, c := range []string{folder, filepath.Join(folder, ".hermes"), filepath.Join(folder, "home"), filepath.Join(folder, "native", "home")} {
		if sysinfo.Exists(filepath.Join(c, "config.yaml")) {
			return c, folder
		}
	}
	return folder, folder
}

// Candidates are the usual places Hermes keeps its settings on this OS.
func Candidates(env *sysinfo.Env) []string {
	var c []string
	if v := os.Getenv("HERMES_HOME"); v != "" {
		c = append(c, v)
	}
	if env.OS == "windows" {
		c = append(c, filepath.Join(env.LocalAppData(), "hermes"), `C:\Hermes`)
	}
	return append(c, env.Path(".hermes"), env.Path(".local", "share", "hermes"))
}

func find(env *sysinfo.Env) *install {
	folders := Candidates(env)
	if env.HermesHome != "" {
		folders = []string{env.HermesHome}
	}
	var in *install
	for _, f := range folders {
		root, ir := Resolve(f)
		if sysinfo.Exists(filepath.Join(root, "config.yaml")) {
			in = &install{Root: root, InstallRoot: ir}
			break
		}
	}
	if in == nil {
		if env.HermesHome != "" {
			root, ir := Resolve(env.HermesHome)
			in = &install{Root: root, InstallRoot: ir}
		} else {
			in = &install{}
		}
	}
	in.Model, in.Runtime = map[string]string{}, map[string]string{}
	if in.Root != "" {
		in.Config = filepath.Join(in.Root, "config.yaml")
		if b, err := os.ReadFile(in.Config); err == nil {
			var doc map[string]any
			if err := yaml.Unmarshal(b, &doc); err != nil {
				in.ConfigErr = err.Error()
			} else {
				in.ConfigOK = true
				in.Model = flat(doc["model"])
				in.Runtime = flat(doc["local_runtime"])
			}
		}
		if b, err := os.ReadFile(filepath.Join(in.Root, "runtimes", "llamacpp", "server.json")); err == nil {
			_ = json.Unmarshal(b, &in.ServerJSON)
		}
	}
	in.Exe = findExe(env, in)
	return in
}

func flat(v any) map[string]string {
	out := map[string]string{}
	m, ok := v.(map[string]any)
	if !ok {
		return out
	}
	for k, val := range m {
		switch t := val.(type) {
		case map[string]any:
			continue
		case []any:
			var parts []string
			for _, x := range t {
				parts = append(parts, fmt.Sprint(x))
			}
			out[k] = strings.Join(parts, ",")
		case nil:
			out[k] = ""
		default:
			out[k] = fmt.Sprint(t)
		}
	}
	return out
}

func findExe(env *sysinfo.Env, in *install) string {
	var extra []string
	for _, base := range []string{in.Root, in.InstallRoot} {
		if base == "" {
			continue
		}
		extra = append(extra, filepath.Join(base, "bin", "hermes.exe"), filepath.Join(base, "bin", "hermes"),
			filepath.Join(base, "hermes-agent", "venv", "bin", "hermes"), filepath.Join(base, "hermes-agent", ".venv", "bin", "hermes"))
	}
	extra = append(extra, env.Path(".local", "bin", "hermes"))
	return env.Which("hermes", extra...)
}

func (hermes) Want(ctx context.Context, env *sysinfo.Env, w *plugin.Wants) {
	in := find(env)
	w.Note(id, in)
	if in.ServerJSON != nil {
		w.Add(fmt.Sprint(in.ServerJSON["base_url"]), "Hermes managed model server (server.json)", fmt.Sprint(in.ServerJSON["api_key"]))
	}
	key := in.Model["api_key"]
	if key == "ollama" {
		key = ""
	}
	w.Add(in.Model["base_url"], "Hermes config.yaml model.base_url", key)
	for _, p := range regexp.MustCompile(`\d+`).FindAllString(in.Runtime["detect_ports"], -1) {
		w.Add("http://127.0.0.1:"+p, "Hermes config.yaml local_runtime.detect_ports", "")
	}
}

func (h hermes) Discover(ctx context.Context, env *sysinfo.Env, snap *core.Snapshot) []*core.Component {
	in := find(env)
	running := false
	for _, p := range snap.Processes {
		if p.Component == id {
			running = true
		}
	}
	if !in.ConfigOK && in.ConfigErr == "" && in.Exe == "" && !running && env.HermesHome == "" {
		return nil
	}
	c := &core.Component{ID: id, Plugin: id, Kind: core.KindHarness, Name: "Hermes", Installed: in.Exe != "" || in.ConfigOK,
		Running: running, Exe: in.Exe, Home: in.Root, Private: map[string]any{"install": in}}
	full := hutil.Version(ctx, env, in.Exe, []string{"HERMES_HOME=" + in.Root}, "--version")
	c.Version = full
	// "Hermes Agent v0.23.6 (2026.9.24) · stable · local a6d6..." -> "v0.23.6"; the full text goes in the details.
	if m := shortVersionRE.FindString(full); m != "" && !strings.HasPrefix(full, "error:") {
		c.Version = m
		c.Details = append(c.Details, core.KV{Key: "Version", Value: full})
	}
	mode := modelMode(in)
	modelName := firstNonEmpty(in.Model["default"], in.Model["model"])
	c.Summary = fmt.Sprintf("%s; model %s", modeText(mode, in), firstNonEmpty(modelName, "(not set)"))
	keys := sortedKeys(in.Model)
	for _, k := range keys {
		c.Settings = append(c.Settings, core.KV{Key: "model." + k, Value: core.Mask(k, in.Model[k])})
	}
	for _, k := range sortedKeys(in.Runtime) {
		c.Settings = append(c.Settings, core.KV{Key: "local_runtime." + k, Value: core.Mask(k, in.Runtime[k])})
	}
	if in.Root != in.InstallRoot && in.InstallRoot != "" {
		c.Details = append(c.Details, core.KV{Key: "Install folder", Value: in.InstallRoot})
	}
	c.Details = append(c.Details, core.KV{Key: "Settings file", Value: in.Config})
	for _, ep := range snap.Endpoints {
		for _, s := range ep.Sources {
			if strings.HasPrefix(s, "Hermes") {
				c.Endpoints = append(c.Endpoints, ep.Root)
				break
			}
		}
	}
	c.Logs = logs(in)
	if in.Exe != "" {
		c.Actions = []core.Action{
			{ID: "hermes:doctor", Component: id, Name: "hermes doctor", Description: "Hermes checks its own settings and the programs it depends on (checks only, no fixes)."},
			{ID: "hermes:dump", Component: id, Name: "hermes dump", Description: "Hermes writes a support summary of its setup (API keys hidden)."},
		}
	}
	return []*core.Component{c}
}

func logs(in *install) []core.LogSource {
	var out []core.LogSource
	if in.Root == "" {
		return nil
	}
	logDir := filepath.Join(in.Root, "logs")
	_ = filepath.WalkDir(logDir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && regexp.MustCompile(`\.log(\.\d+)?$`).MatchString(d.Name()) {
			rel, _ := filepath.Rel(logDir, p)
			out = append(out, engines.FileLog(p, rel)...)
		}
		return nil
	})
	// The model (Qwen etc.) has no log of its own: its server's log shows it loading and failing.
	for _, base := range []string{in.InstallRoot, in.Root, filepath.Dir(in.Root)} {
		out = append(out, engines.FileLog(filepath.Join(base, "llama", "server.log"), "model server - llama.cpp server.log")...)
		out = append(out, engines.FilesIn(filepath.Join(base, "ollama"), `^(server|app)(-\d+)?\.log$`, "model server - Ollama ")...)
	}
	_ = filepath.WalkDir(filepath.Join(in.Root, "runtimes"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(d.Name(), ".log") {
			rel, _ := filepath.Rel(in.Root, p)
			out = append(out, engines.FileLog(p, "model server - "+rel)...)
		}
		return nil
	})
	seen := map[string]bool{}
	var uniq []core.LogSource
	for _, l := range out {
		if seen[l.Path] {
			continue
		}
		seen[l.Path] = true
		l.Component, l.ID = id, id+":"+l.Name
		if l.Name == "agent.log" {
			uniq = append([]core.LogSource{l}, uniq...) // the most useful one first
		} else {
			uniq = append(uniq, l)
		}
	}
	return uniq
}

func modelMode(in *install) string {
	provider := strings.ToLower(in.Model["provider"])
	base := in.Model["base_url"]
	switch {
	case provider == "llamacpp" || provider == "llama.cpp" || provider == "llama-cpp":
		return "llamacpp"
	case provider == "ollama" || provider == "lmstudio":
		return provider
	case base != "" && core.IsLocalURL(base):
		if core.URLPort(base) == 11434 {
			return "ollama"
		}
		return "local"
	case strings.EqualFold(in.Runtime["enabled"], "true"):
		return "llamacpp"
	case provider != "":
		return "online"
	}
	return "unknown"
}

func modeText(mode string, in *install) string {
	switch mode {
	case "llamacpp":
		return "local model run by Hermes (llama.cpp)"
	case "ollama":
		return "local model run by Ollama"
	case "lmstudio":
		return "local model run by LM Studio"
	case "local":
		return "local model server at " + in.Model["base_url"]
	case "online":
		return "online provider " + in.Model["provider"]
	}
	return "model not set in config.yaml"
}

func (hermes) Check(ctx context.Context, env *sysinfo.Env, snap *core.Snapshot, c *core.Component) []core.Check {
	in := c.Private["install"].(*install)
	var out []core.Check
	add := func(l core.Level, name, detail, advice string) {
		out = append(out, core.Check{Level: l, Component: id, Name: name, Detail: detail, Advice: advice})
	}
	if in.Root == "" || !sysinfo.IsDir(in.Root) {
		add(core.Fail, "Hermes folder", "Not found: "+firstNonEmpty(in.Root, env.HermesHome),
			"Hermes is not installed for this user, or lives in another folder. Pick it with :hermes <folder>.")
		return out
	}
	where := in.Root
	if in.InstallRoot != "" && in.InstallRoot != in.Root {
		where = in.InstallRoot + " (settings in " + in.Root + ")"
	}
	add(core.OK, "Hermes folder", where, "")
	switch {
	case in.ConfigErr != "":
		add(core.Fail, "Hermes settings", "config.yaml cannot be read: "+in.ConfigErr, "Fix the YAML (a stray tab or wrong indentation is the usual cause), or run \"hermes setup\".")
	case in.ConfigOK:
		add(core.OK, "Hermes settings", "config.yaml found", "")
	default:
		add(core.Fail, "Hermes settings", "No config.yaml in "+in.Root+" (also looked in .hermes, home and native/home)", "Pick the folder Hermes uses, or run \"hermes setup\".")
	}
	switch {
	case in.Exe == "":
		add(core.Warn, "Hermes program", "hermes not found on PATH or in the Hermes folder", "Hermes Desktop can still work. For the command line, reinstall with the official installer.")
	case c.Version == hutil.Checking:
		add(core.Info, "Hermes program", in.Exe+" - checking version...", "")
	case strings.HasPrefix(c.Version, "error:"):
		add(core.Fail, "Hermes program", in.Exe+" - "+c.Version, "Hermes itself fails to start: run \"hermes doctor\" in a terminal, or reinstall.")
	default:
		add(core.OK, "Hermes program", in.Exe+" - "+c.Version, "")
	}
	var procs []string
	for _, p := range snap.Processes {
		if p.Component == id {
			procs = append(procs, p.Role)
		}
	}
	if len(procs) > 0 {
		add(core.OK, "Hermes running", fmt.Sprintf("%d process(es): %s", len(procs), strings.Join(dedupe(procs), ", ")), "")
	} else {
		add(core.Info, "Hermes running", "No Hermes process is running right now", "Start Hermes (Hermes Desktop, or \"hermes\" in a terminal), then refresh.")
	}
	mode := modelMode(in)
	add(core.Info, "Hermes model setup", c.Summary, "")
	if mode == "online" || mode == "unknown" {
		if e := recentErrors(in); e != nil {
			out = append(out, *e)
		}
		return out
	}
	// The server Hermes uses: base_url when it names one, else the one it started (server.json), else any.
	base := in.Model["base_url"]
	var targets []*core.Endpoint
	if base != "" && core.IsLocalURL(base) && mode != "llamacpp" {
		if ep := snap.Endpoint(core.URLRoot(base)); ep != nil {
			targets = append(targets, ep)
		}
	} else {
		for _, r := range c.Endpoints {
			targets = append(targets, snap.Endpoint(r))
		}
		for _, ep := range snap.Endpoints {
			if ep.Engine == "llamacpp" && !containsEp(targets, ep) {
				targets = append(targets, ep)
			}
		}
	}
	var ready, loading []*core.Endpoint
	for _, ep := range targets {
		if ep.Ready {
			ready = append(ready, ep)
		} else if strings.HasPrefix(ep.State, "Loading") {
			loading = append(loading, ep)
		}
	}
	var elsewhere []*core.Endpoint
	for _, ep := range snap.Endpoints {
		if ep.Ready && ep.Engine != "openwebui" && !containsEp(targets, ep) {
			elsewhere = append(elsewhere, ep)
		}
	}
	switch {
	case len(ready) == 0 && len(elsewhere) > 0 && base != "":
		add(core.Fail, "Hermes model server", fmt.Sprintf("Hermes is set to use %s, which is not answering; %s is running at %s instead", core.URLRoot(base), elsewhere[0].Engine, elsewhere[0].Root),
			"Hermes and the running server do not match. Pick your model again (Hermes Desktop: Settings > Providers > Local Models > Use; or \"hermes model\").")
	case len(ready) > 0:
		e := ready[0]
		d := fmt.Sprintf("%s at %s is ready", e.Engine, e.Root)
		if len(e.Loaded) > 0 {
			d += "; loaded: " + strings.Join(e.Loaded, ", ")
		}
		add(core.OK, "Hermes model server", d, "")
		if e.Context > 0 && e.Context < 64000 {
			add(core.Warn, "Hermes context window", fmt.Sprintf("The server gives %d tokens; Hermes needs at least 64K", e.Context),
				"Restart the model from Hermes (Settings > Providers > Local Models, or \"hermes model\"), or give the server more context (llama.cpp -c 65536; Ollama OLLAMA_CONTEXT_LENGTH=65536).")
		} else if e.Context > 0 {
			add(core.OK, "Hermes context window", fmt.Sprintf("%d tokens", e.Context), "")
		}
	case len(loading) > 0:
		add(core.Warn, "Hermes model server", loading[0].Root+" is still loading the model", "Wait a minute. If it never finishes, the machine may be short of memory.")
	default:
		advice := "Hermes starts its model server when it needs it. If Hermes is running and this stays red, pick your model again (\"hermes model\" > Local models). Its log (agent.log) shows why it stopped."
		switch {
		case mode == "ollama":
			advice = "Start Ollama, then refresh."
		case mode == "lmstudio":
			advice = "Open LM Studio and start its local server."
		case in.InstallRoot != "" && (sysinfo.Exists(filepath.Join(in.InstallRoot, "Hermes.bat")) || sysinfo.Exists(filepath.Join(in.InstallRoot, "start.bat"))):
			advice = "This is a kit install: its model server runs only while Hermes is started with the kit's start.bat or Hermes.bat. See llama\\server.log in " + in.InstallRoot + "."
		}
		lvl := core.Warn
		if len(procs) > 0 {
			lvl = core.Fail
		}
		add(lvl, "Hermes model server", "No model server Hermes uses is answering", advice)
	}
	if mode == "llamacpp" {
		n := 0
		_ = filepath.WalkDir(filepath.Join(in.Root, "models"), func(p string, d os.DirEntry, err error) error {
			if err == nil && strings.HasSuffix(d.Name(), ".gguf") {
				n++
			}
			return nil
		})
		if n == 0 {
			add(core.Warn, "Hermes model files", "No .gguf model in "+filepath.Join(in.Root, "models"), "Download one (Settings > Providers > Local Models, or \"hermes model\").")
		}
	}
	add2 := recentErrors(in)
	if add2 != nil {
		out = append(out, *add2)
	}
	return out
}

var shortVersionRE = regexp.MustCompile(`v\d+\.\d+(\.\d+)?`)

var (
	stampRE    = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2}[ T]\d{2}:\d{2})`)
	errLineRE  = regexp.MustCompile(`(?i)\b(ERROR|CRITICAL|FATAL)\b|Traceback|Exception:`)
	providerRE = regexp.MustCompile(`provider=(\S+)`)
	httpCodeRE = regexp.MustCompile(`(?i)(?:Error code|HTTP):? (\d{3})`)
)

// providerProblems explains the HTTP errors online providers give.
var providerProblems = map[string][2]string{
	"402": {"is out of credit (402 Insufficient Balance / payment required)", "Top up the provider account, or pick another provider or model (\"hermes model\")."},
	"401": {"refuses the API key (401 Unauthorized)", "The key is wrong or expired. Set it again (\"hermes model\" or Hermes Desktop Settings > Providers)."},
	"403": {"refuses access (403 Forbidden)", "The key has no access to this model. Check the provider account or pick another model."},
	"429": {"is rate limiting (429 Too Many Requests)", "Wait a while, or use a plan with higher limits."},
}

func recentErrors(in *install) *core.Check {
	path := filepath.Join(in.Root, "logs", "errors.log")
	st, err := os.Stat(path)
	if err != nil {
		return &core.Check{Level: core.Info, Component: id, Name: "Hermes recent errors", Detail: "No errors.log yet"}
	}
	lines, _ := core.TailFile(path, 2000)
	since := time.Now().Add(-24 * time.Hour).Format("2006-01-02 15:04")
	var hits []string
	errs := 0
	recent := false
	lastCode, lastProvider := "", ""
	for _, l := range lines {
		// Lines without a time stamp (tracebacks) belong to the last stamped line.
		if m := stampRE.FindStringSubmatch(l); m != nil {
			recent = strings.Replace(m[1], "T", " ", 1) >= since
		}
		if !recent || !core.LogProblem.MatchString(l) {
			continue
		}
		if stampRE.MatchString(l) {
			hits = append(hits, l)
			if errLineRE.MatchString(l) {
				errs++
			}
		}
		if m := httpCodeRE.FindStringSubmatch(l); m != nil {
			if _, ok := providerProblems[m[1]]; ok {
				lastCode = m[1]
				if p := providerRE.FindStringSubmatch(l); p != nil {
					lastProvider = p[1]
				}
			}
		}
	}
	if len(hits) == 0 {
		return &core.Check{Level: core.OK, Component: id, Name: "Hermes recent errors", Detail: "None in errors.log in the last 24 h (last written " + core.Age(time.Since(st.ModTime())) + " ago)"}
	}
	last := core.Scrub(hits[len(hits)-1])
	if len(last) > 160 {
		last = last[:160] + "..."
	}
	if p, ok := providerProblems[lastCode]; ok {
		who := "The online model provider"
		if lastProvider != "" {
			who = "The provider " + lastProvider
		}
		lvl := core.Warn
		if lastCode == "402" || lastCode == "401" {
			lvl = core.Fail
		}
		return &core.Check{Level: lvl, Component: id, Name: "Hermes provider", Detail: fmt.Sprintf("%s %s - seen in errors.log in the last 24 h (%d error(s))", who, p[0], errs),
			Advice: p[1]}
	}
	return &core.Check{Level: core.Warn, Component: id, Name: "Hermes recent errors",
		Detail: fmt.Sprintf("%d error(s) and %d warning(s) in errors.log in the last 24 h. Latest: %s", errs, len(hits)-errs, last),
		Advice: "Open the logs (:logs), choose Hermes errors.log and press s for problems only."}
}

// RunAction runs hermes doctor or hermes dump, streaming its output.
func (hermes) RunAction(ctx context.Context, env *sysinfo.Env, snap *core.Snapshot, c *core.Component, action string, out io.Writer) error {
	in := c.Private["install"].(*install)
	args := map[string][]string{"hermes:doctor": {"doctor"}, "hermes:dump": {"dump"}}[action]
	if args == nil {
		return fmt.Errorf("unknown action %s", action)
	}
	cmd := exec.CommandContext(ctx, in.Exe, args...)
	cmd.Env = append(os.Environ(), "HERMES_HOME="+in.Root, "NO_COLOR=1", "PYTHONUTF8=1", "TERM=dumb")
	cmd.Dir = in.Root
	return hutil.Stream(cmd, out)
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func sortedKeys(m map[string]string) []string {
	var k []string
	for x := range m {
		k = append(k, x)
	}
	for i := 1; i < len(k); i++ {
		for j := i; j > 0 && k[j] < k[j-1]; j-- {
			k[j], k[j-1] = k[j-1], k[j]
		}
	}
	return k
}

func dedupe(list []string) []string {
	count := map[string]int{}
	var order []string
	for _, s := range list {
		if count[s] == 0 {
			order = append(order, s)
		}
		count[s]++
	}
	for i, s := range order {
		if count[s] > 1 {
			order[i] = fmt.Sprintf("%s x%d", s, count[s])
		}
	}
	return order
}

func containsEp(list []*core.Endpoint, e *core.Endpoint) bool {
	for _, x := range list {
		if x == e {
			return true
		}
	}
	return false
}
