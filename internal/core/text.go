package core

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
)

var secretKeyRE = regexp.MustCompile(`(?i)(key|token|secret|password|passwd|credential|auth)`)

var secretTextREs = []struct {
	re  *regexp.Regexp
	rep string
}{
	{regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._\-]{8,}`), "${1}****"},
	{regexp.MustCompile(`\b(sk-ant|sk|hf|gsk|xai|pk|ghp|gho|github_pat)[-_][A-Za-z0-9_\-]{12,}`), "${1}-****"},
	{regexp.MustCompile(`(?i)((?:api[_-]?key|token|secret|password)["']?\s*[:=]\s*)["']?[^\s"',}]{4,}`), "${1}****"},
}

// Scrub hides API keys, tokens and passwords in free text.
func Scrub(s string) string {
	for _, r := range secretTextREs {
		s = r.re.ReplaceAllString(s, r.rep)
	}
	return s
}

// Mask hides a setting's value when its name says it is a secret.
func Mask(key, value string) string {
	v := strings.TrimSpace(value)
	low := strings.ToLower(v)
	if v != "" && secretKeyRE.MatchString(key) && low != "ollama" && low != "none" && low != "null" && low != `""` {
		return "**** (hidden)"
	}
	return Scrub(value)
}

// Log colouring, the same rules as Regno Hermes Doctor.
var (
	LogError = regexp.MustCompile(`(?i)\b(ERROR|CRITICAL|FATAL|EXCEPTION|PANIC)\b|Traceback|Exception:|\bfailed\b|out of memory|insufficient|` +
		`requires more system memory|cannot|can't|segmentation fault|core dumped|WinError|\| 5\d\d \|`)
	LogWarn    = regexp.MustCompile(`(?i)\bWARN(ING)?\b|timed out|timeout|refused|pending|retry|retrying|slow|\| 4\d\d \|`)
	LogGood    = regexp.MustCompile(`(?i)model loaded|server is listening|listening on|\bready\b|all checks passed|\bstarted\b`)
	LogDebug   = regexp.MustCompile(`(?i)\bDEBUG\b|\bTRACE\b`)
	LogProblem = regexp.MustCompile(`(?i)\b(WARNING|WARN|ERROR|CRITICAL|FATAL)\b|Traceback|Exception:|failed|refused|timed out|timeout|pending`)
	LogStamp   = regexp.MustCompile(`^(time=)?\d{4}-\d{2}-\d{2}[ T][\d:.,]+([+-]\d{2}:?\d{2}|Z)?|^\[GIN\] \d{4}/\d{2}/\d{2} - [\d:]+|^[A-Z][a-z]{2} [ \d]\d [\d:]{8}`)
)

// LineLevel is "err", "warn", "ok", "dim" or "" for a log line.
func LineLevel(line string) string {
	switch {
	case LogError.MatchString(line):
		return "err"
	case LogWarn.MatchString(line):
		return "warn"
	case LogGood.MatchString(line):
		return "ok"
	case LogDebug.MatchString(line):
		return "dim"
	}
	return ""
}

// TailFile returns the last n lines of a file, reading from the end so big logs stay quick.
func TailFile(path string, n int) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := st.Size()
	var data []byte
	const block = 64 * 1024
	for size > 0 && bytes.Count(data, []byte{'\n'}) <= n {
		step := int64(block)
		if step > size {
			step = size
		}
		size -= step
		buf := make([]byte, step)
		if _, err := f.ReadAt(buf, size); err != nil && err != io.EOF {
			return nil, err
		}
		data = append(buf, data...)
	}
	text := strings.ReplaceAll(string(bytes.ToValidUTF8(data, []byte("?"))), "\r\n", "\n")
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines, nil
}

// Size formats bytes for people.
func Size(n uint64) string {
	const k = 1024
	switch {
	case n >= k*k*k:
		return fmt.Sprintf("%.1f GB", float64(n)/(k*k*k))
	case n >= k*k:
		return fmt.Sprintf("%.1f MB", float64(n)/(k*k))
	case n >= k:
		return fmt.Sprintf("%.1f KB", float64(n)/k)
	}
	return fmt.Sprintf("%d B", n)
}

// Age formats a duration short, like k9s: 45s, 12m, 3h05m, 2d4h.
func Age(d time.Duration) string {
	s := int64(d.Seconds())
	if s < 0 {
		s = 0
	}
	switch {
	case s < 120:
		return fmt.Sprintf("%ds", s)
	case s < 7200:
		return fmt.Sprintf("%dm", s/60)
	case s < 172800:
		return fmt.Sprintf("%dh%02dm", s/3600, (s%3600)/60)
	}
	return fmt.Sprintf("%dd%dh", s/86400, (s%86400)/3600)
}

var ansiRE = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07]*\x07|\r`)

// StripANSI removes terminal colour codes.
func StripANSI(s string) string { return ansiRE.ReplaceAllString(s, "") }
