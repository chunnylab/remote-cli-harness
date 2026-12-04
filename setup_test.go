package main

import (
	"bufio"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSetupHelpers(t *testing.T) {
	if got := maskSecret(""); got != "(not set)" {
		t.Fatalf("empty mask: %q", got)
	}
	if got := maskSecret("12345678"); got != "****" {
		t.Fatalf("short mask: %q", got)
	}
	if got := maskSecret("1234567890abcdef"); got != "1234...cdef" {
		t.Fatalf("long mask: %q", got)
	}

	sec, err := generateTOTPSecret()
	if err != nil || len(sec) != 32 {
		t.Fatalf("totp secret: %q %v", sec, err)
	}

	if got, err := validateChatIDs(" 123, -100456 "); err != nil || got != "123,-100456" {
		t.Fatalf("validateChatIDs: %q %v", got, err)
	}
	if _, err := validateChatIDs("123,abc"); err == nil {
		t.Fatal("expected error on non-numeric chat ID")
	}
}

func TestWriteAndReadEnvFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", ".env")
	in := map[string]string{
		"TELEGRAM_BOT_TOKEN":        "12345:ABC",
		"TELEGRAM_ALLOWED_CHAT_IDS": "-100999",
		"SAY_PROGRAMS":              "claude,agy",
		"UNLOCK_MINUTES":            "15",
		"TOTP_SECRET":               "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ",
		"WATCH_TOPIC_ID":            "42",
	}
	if err := writeEnvFile(path, in); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("env file perm = %o, want 0600", perm)
	}
	got := readEnvMap(path)
	for k, want := range in {
		if got[k] != want {
			t.Fatalf("%s = %q, want %q", k, got[k], want)
		}
	}
}

func TestSetupInteractiveFlowWithAutoDetect(t *testing.T) {
	var calledGetMe, calledSetCommands, calledGetUpdates bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			calledGetMe = true
			_, _ = w.Write([]byte(`{"ok":true,"result":{"username":"my_remote_bot","first_name":"Remote CLI"}}`))
		case strings.HasSuffix(r.URL.Path, "/setMyCommands"):
			calledSetCommands = true
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			calledGetUpdates = true
			_, _ = w.Write([]byte(`{"ok":true,"result":[{"update_id":10,"message":{"chat":{"id":-100123456,"type":"supergroup","title":"Dev Ops"}}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	envPath := filepath.Join(t.TempDir(), ".env")
	// Answers:
	// 1. Token
	// 2. Chat ID -> auto
	// 2b. Confirm detected chat ID -> Y
	// 3. Harness programs -> claude,agy,codex
	// 4. Generate TOTP -> y
	// 4b. Unlock minutes -> 15
	// 5. Fallback topic -> (empty)
	// 6. Restart service -> y
	input := strings.Join([]string{
		"123456:TESTTOKEN",
		"auto",
		"y",
		"claude,agy,codex",
		"y",
		"15",
		"",
		"y",
	}, "\n") + "\n"

	var out bytes.Buffer
	restarted := false
	ioCfg := &setupIO{
		in:         bufio.NewReader(strings.NewReader(input)),
		out:        &out,
		httpClient: srv.Client(),
		apiBase:    srv.URL,
		detectTmux: func(context.Context) []string { return []string{"bash", "claude"} },
		restartSvc: func(context.Context) error { restarted = true; return nil },
	}
	if err := ioCfg.run(context.Background(), envPath); err != nil {
		t.Fatalf("setup failed: %v\noutput:\n%s", err, out.String())
	}

	if !calledGetMe || !calledSetCommands || !calledGetUpdates {
		t.Fatalf("expected Telegram API calls: getMe=%v setMyCommands=%v getUpdates=%v", calledGetMe, calledSetCommands, calledGetUpdates)
	}
	if !restarted {
		t.Fatal("expected systemd service restart to be invoked")
	}

	saved := readEnvMap(envPath)
	if saved["TELEGRAM_BOT_TOKEN"] != "123456:TESTTOKEN" {
		t.Fatalf("token = %q", saved["TELEGRAM_BOT_TOKEN"])
	}
	if saved["TELEGRAM_ALLOWED_CHAT_IDS"] != "-100123456" {
		t.Fatalf("chat IDs = %q", saved["TELEGRAM_ALLOWED_CHAT_IDS"])
	}
	if saved["SAY_PROGRAMS"] != "claude,agy,codex" {
		t.Fatalf("say programs = %q", saved["SAY_PROGRAMS"])
	}
	if saved["UNLOCK_MINUTES"] != "15" {
		t.Fatalf("unlock minutes = %q", saved["UNLOCK_MINUTES"])
	}
	if len(saved["TOTP_SECRET"]) != 32 {
		t.Fatalf("expected generated 32-char TOTP secret, got %q", saved["TOTP_SECRET"])
	}
	if !strings.Contains(out.String(), "otpauth://totp/remote-cli-harness?secret=") {
		t.Fatalf("expected otpauth URI in output:\n%s", out.String())
	}
}

func TestRunDetectChatIDAppendsAndRestoresService(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			_, _ = w.Write([]byte(`{"ok":true,"result":{"id":1,"is_bot":true,"first_name":"TestBot","username":"test_bot"}}`))
		case strings.HasSuffix(r.URL.Path, "/getUpdates"):
			_, _ = w.Write([]byte(`{"ok":true,"result":[{"update_id":10,"message":{"chat":{"id":-1005900800570,"type":"supergroup","title":"Remote CLI"}}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	envPath := filepath.Join(t.TempDir(), ".env")
	if err := writeEnvFile(envPath, map[string]string{
		"TELEGRAM_BOT_TOKEN":        "123456:TESTTOKEN",
		"TELEGRAM_ALLOWED_CHAT_IDS": "8670218518",
	}); err != nil {
		t.Fatal(err)
	}

	paused, restored := false, false
	var out bytes.Buffer
	ioCfg := &setupIO{
		in:         bufio.NewReader(strings.NewReader("y\n")),
		out:        &out,
		httpClient: srv.Client(),
		apiBase:    srv.URL,
		pauseSvc: func(context.Context) func() {
			paused = true
			return func() { restored = true }
		},
	}
	if err := ioCfg.runDetectChatID(context.Background(), envPath, false); err != nil {
		t.Fatalf("runDetectChatID failed: %v\noutput:\n%s", err, out.String())
	}
	if !paused || !restored {
		t.Fatalf("expected pause and restore around detect, paused=%v restored=%v", paused, restored)
	}
	saved := readEnvMap(envPath)
	if saved["TELEGRAM_ALLOWED_CHAT_IDS"] != "8670218518,-1005900800570" {
		t.Fatalf("chat IDs = %q", saved["TELEGRAM_ALLOWED_CHAT_IDS"])
	}
}

// Before the fix this looped forever: an empty token answer from a closed stdin
// counted as "yes, try another token".
func TestSetupExitsWhenStdinIsClosed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	envPath := filepath.Join(t.TempDir(), ".env")
	var out bytes.Buffer
	ioCfg := &setupIO{
		in:         bufio.NewReader(strings.NewReader("")),
		out:        &out,
		httpClient: srv.Client(),
		apiBase:    srv.URL,
	}
	err := ioCfg.run(context.Background(), envPath)
	if err == nil || !strings.Contains(err.Error(), "interactive terminal") {
		t.Fatalf("expected interactive terminal error, got %v\noutput:\n%s", err, out.String())
	}
}

func TestFormatEnvFilePreservesSTTAndCustomKeys(t *testing.T) {
	out := formatEnvFile(map[string]string{
		"TELEGRAM_BOT_TOKEN":        "123:abc",
		"TELEGRAM_ALLOWED_CHAT_IDS": "-100999",
		"SAY_PROGRAMS":              "claude,agy",
		"UNLOCK_MINUTES":            "10",
		"STT_BIN":                   "/usr/local/bin/typhoon-asr",
		"STT_MODEL":                 "/opt/model",
		"CUSTOM_VAR":                "keep-me",
	})
	for _, want := range []string{
		"STT_BIN=/usr/local/bin/typhoon-asr",
		"STT_MODEL=/opt/model",
		"CUSTOM_VAR=keep-me",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in formatted env:\n%s", want, out)
		}
	}
}

func TestSetupTgCallRedactsTokenOnNetworkError(t *testing.T) {
	s := &setupIO{
		apiBase: "http://127.0.0.1:1",
		httpClient: &http.Client{
			Timeout: time.Second,
		},
	}
	_, err := s.tgCall(context.Background(), "999999:SUPER_SECRET_TOKEN", "getMe", nil)
	if err == nil {
		t.Fatal("expected network error")
	}
	if strings.Contains(err.Error(), "SUPER_SECRET_TOKEN") {
		t.Fatalf("bot token leaked in error: %v", err)
	}
}
