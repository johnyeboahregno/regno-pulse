package core

import (
	"strings"
	"testing"
)

func TestScrub(t *testing.T) {
	for _, in := range []string{
		"Authorization: Bearer abcdefghijklmnop1234",
		"key sk-ant-api03-ABCDEFGHIJKLMNOPQRSTU",
		`{"api_key": "hunter2hunter2"}`,
		"OPENAI_API_KEY=sk-proj-abcdefghijklmnop",
		"token: ghp_abcdefghijklmnopqrstuvwxyz",
	} {
		out := Scrub(in)
		for _, secret := range []string{"abcdefghijklmnop1234", "ABCDEFGHIJKLMNOPQRSTU", "hunter2hunter2", "abcdefghijklmnop", "abcdefghijklmnopqrstuvwxyz"} {
			if strings.Contains(out, secret) {
				t.Errorf("Scrub(%q) = %q still shows a secret", in, out)
			}
		}
	}
	if got := Scrub("model loaded in 3.2 s"); got != "model loaded in 3.2 s" {
		t.Errorf("ordinary text changed: %q", got)
	}
}

func TestMask(t *testing.T) {
	if Mask("api_key", "abc123secret") == "abc123secret" {
		t.Error("api_key not masked")
	}
	if Mask("api_key", "ollama") != "ollama" {
		t.Error("placeholder key 'ollama' should be shown")
	}
	if Mask("model", "qwen3") != "qwen3" {
		t.Error("model masked")
	}
}

func TestURLRoot(t *testing.T) {
	for in, want := range map[string]string{
		"http://localhost:11434/v1":    "http://127.0.0.1:11434",
		"http://0.0.0.0:8080/v1/":      "http://127.0.0.1:8080",
		"http://127.0.0.1:1234/api/v0": "http://127.0.0.1:1234",
		"https://openrouter.ai/api/v1": "https://openrouter.ai",
	} {
		if got := URLRoot(in); got != want {
			t.Errorf("URLRoot(%q) = %q, want %q", in, got, want)
		}
	}
	if !IsLocalURL("http://localhost:8080") || IsLocalURL("https://api.openai.com/v1") {
		t.Error("IsLocalURL")
	}
}

func TestLineLevel(t *testing.T) {
	for in, want := range map[string]string{
		"2026-01-01 ERROR boom":            "err",
		"WARNING: slow":                    "warn",
		"main: server is listening on ...": "ok",
		"just text":                        "",
	} {
		if got := LineLevel(in); got != want {
			t.Errorf("LineLevel(%q) = %q, want %q", in, got, want)
		}
	}
}
