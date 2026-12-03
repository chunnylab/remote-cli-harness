package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExecuteDoctorAllOK(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"result": map[string]any{"id": 1, "username": "harness_test_bot"},
			})
		case strings.HasSuffix(r.URL.Path, "/getChat"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"result": map[string]any{"id": -100123456, "type": "supergroup", "is_forum": true},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	if err := os.WriteFile(envPath, []byte("TELEGRAM_BOT_TOKEN=123:abc\nTELEGRAM_ALLOWED_CHAT_IDS=-100123456\n"), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	var out bytes.Buffer
	opts := doctorOptions{
		envPath:       envPath,
		apiBase:       srv.URL,
		dockerEnvPath: filepath.Join(dir, ".no-dockerenv"),
		httpClient:    srv.Client(),
		stdout:        &out,
		lookPath: func(name string) (string, error) {
			return "/usr/bin/" + name, nil
		},
		runCmd: func(_ context.Context, _ string, _ ...string) (string, error) {
			return "active", nil
		},
	}

	if err := executeDoctor(context.Background(), opts); err != nil {
		t.Fatalf("executeDoctor error: %v\noutput:\n%s", err, out.String())
	}
	got := out.String()
	for _, want := range []string{"@harness_test_bot", "Topics (forum) enabled", "remote-cli-harness.service is active"} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in output:\n%s", want, got)
		}
	}
}

func TestExecuteDoctorFailsWhenTopicsDisabled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"result": map[string]any{"id": 1, "username": "harness_test_bot"},
			})
		case strings.HasSuffix(r.URL.Path, "/getChat"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"result": map[string]any{"id": -100123456, "type": "supergroup", "is_forum": false},
			})
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	if err := os.WriteFile(envPath, []byte("TELEGRAM_BOT_TOKEN=123:abc\nTELEGRAM_ALLOWED_CHAT_IDS=-100123456\n"), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	var out bytes.Buffer
	opts := doctorOptions{
		envPath:       envPath,
		apiBase:       srv.URL,
		dockerEnvPath: filepath.Join(dir, ".no-dockerenv"),
		httpClient:    srv.Client(),
		stdout:        &out,
		lookPath: func(name string) (string, error) {
			return "/usr/bin/" + name, nil
		},
		runCmd: func(_ context.Context, _ string, _ ...string) (string, error) {
			return "active", nil
		},
	}

	err := executeDoctor(context.Background(), opts)
	if err == nil {
		t.Fatalf("expected error when Topics disabled, output:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "Topics disabled") {
		t.Fatalf("expected Topics disabled in output:\n%s", out.String())
	}
}

func TestExecuteDoctorFailsWhenEnvMissing(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer
	opts := doctorOptions{
		envPath:       filepath.Join(dir, "missing.env"),
		dockerEnvPath: filepath.Join(dir, ".no-dockerenv"),
		stdout:        &out,
		lookPath: func(name string) (string, error) {
			return "/usr/bin/" + name, nil
		},
		runCmd: func(_ context.Context, _ string, _ ...string) (string, error) {
			return "inactive", nil
		},
	}

	err := executeDoctor(context.Background(), opts)
	if err == nil {
		t.Fatalf("expected error when .env is missing")
	}
	if !strings.Contains(out.String(), "not found") {
		t.Fatalf("expected missing .env message in output:\n%s", out.String())
	}
}
