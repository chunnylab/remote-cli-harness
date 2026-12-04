package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupUninstallFixture(t *testing.T) (string, uninstallOptions, *[]string) {
	t.Helper()
	home := t.TempDir()

	installDir := filepath.Join(home, ".local", "lib", "remote-cli-harness")
	linkDir := filepath.Join(home, ".local", "bin")
	configDir := filepath.Join(home, ".config", "remote-cli-harness")
	srcDir := filepath.Join(home, ".local", "src", "remote-cli-harness")
	systemdDir := filepath.Join(home, ".config", "systemd", "user")
	sttDataDir := filepath.Join(home, ".local", "share", "typhoon-asr", "models")

	for _, dir := range []string{installDir, linkDir, configDir, srcDir, systemdDir, sttDataDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	mustWrite := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}

	mustWrite(filepath.Join(installDir, "remote-cli-harness"), "bin")
	mustWrite(filepath.Join(linkDir, "remote-cli-harness"), "link")
	mustWrite(filepath.Join(linkDir, "typhoon-asr"), "stt-bin")
	mustWrite(filepath.Join(sttDataDir, "model.safetensors"), "weights")
	mustWrite(filepath.Join(systemdDir, "remote-cli-harness.service"), "[Unit]\n")
	mustWrite(filepath.Join(srcDir, "README.md"), "# repo\n")
	mustWrite(filepath.Join(configDir, ".env"), strings.Join([]string{
		"TELEGRAM_BOT_TOKEN=123:abc",
		"STT_BIN=/home/user/.local/bin/typhoon-asr",
		"STT_MODEL=/home/user/.local/share/typhoon-asr/models/typhoon-asr-edge",
		"STT_KEYWORDS=hello",
		"STT_CHUNK_SECONDS=25",
		"STT_CMD=custom",
		"UNLOCK_MINUTES=15",
	}, "\n")+"\n")

	var cmds []string
	opts := uninstallOptions{
		homeDir:        home,
		installDir:     installDir,
		linkDir:        linkDir,
		configDir:      configDir,
		srcDir:         srcDir,
		executablePath: filepath.Join(installDir, "remote-cli-harness"),
		dockerEnvPath:  filepath.Join(home, ".no-dockerenv"),
		stdout:         &bytes.Buffer{},
		lookPath: func(file string) (string, error) {
			return "/usr/bin/" + file, nil
		},
		runCmd: func(_ context.Context, name string, args ...string) error {
			cmds = append(cmds, name+" "+strings.Join(args, " "))
			return nil
		},
	}
	return home, opts, &cmds
}

func assertExists(t *testing.T, path string, want bool) {
	t.Helper()
	_, err := os.Stat(path)
	if want && err != nil {
		t.Fatalf("expected %s to exist, got err: %v", path, err)
	}
	if !want && !os.IsNotExist(err) {
		t.Fatalf("expected %s to be removed, got err: %v", path, err)
	}
}

func TestExecuteUninstallPurge(t *testing.T) {
	home, opts, cmds := setupUninstallFixture(t)
	opts.purge = true

	if err := executeUninstall(context.Background(), opts); err != nil {
		t.Fatalf("executeUninstall error: %v", err)
	}

	assertExists(t, filepath.Join(home, ".config", "systemd", "user", "remote-cli-harness.service"), false)
	assertExists(t, filepath.Join(home, ".local", "bin", "remote-cli-harness"), false)
	assertExists(t, filepath.Join(home, ".local", "lib", "remote-cli-harness"), false)
	assertExists(t, filepath.Join(home, ".local", "bin", "typhoon-asr"), false)
	assertExists(t, filepath.Join(home, ".local", "share", "typhoon-asr"), false)
	assertExists(t, filepath.Join(home, ".config", "remote-cli-harness"), false)
	assertExists(t, filepath.Join(home, ".local", "src", "remote-cli-harness"), false)

	gotCmds := strings.Join(*cmds, "\n")
	for _, want := range []string{
		"systemctl --user show-environment",
		"systemctl --user disable --now remote-cli-harness.service",
		"systemctl --user daemon-reload",
	} {
		if !strings.Contains(gotCmds, want) {
			t.Fatalf("expected command %q in:\n%s", want, gotCmds)
		}
	}
}

func TestExecuteUninstallKeepConfigStripsSTT(t *testing.T) {
	home, opts, _ := setupUninstallFixture(t)
	opts.keepConfig = true

	if err := executeUninstall(context.Background(), opts); err != nil {
		t.Fatalf("executeUninstall error: %v", err)
	}

	assertExists(t, filepath.Join(home, ".local", "bin", "remote-cli-harness"), false)
	assertExists(t, filepath.Join(home, ".local", "bin", "typhoon-asr"), false)
	assertExists(t, filepath.Join(home, ".config", "remote-cli-harness"), true)
	assertExists(t, filepath.Join(home, ".local", "src", "remote-cli-harness"), true)

	envBytes, err := os.ReadFile(filepath.Join(home, ".config", "remote-cli-harness", ".env"))
	if err != nil {
		t.Fatalf("read .env: %v", err)
	}
	envText := string(envBytes)
	if !strings.Contains(envText, "TELEGRAM_BOT_TOKEN=123:abc") || !strings.Contains(envText, "UNLOCK_MINUTES=15") {
		t.Fatalf("expected non-STT keys preserved, got:\n%s", envText)
	}
	if strings.Contains(envText, "STT_") {
		t.Fatalf("expected STT_* keys stripped, got:\n%s", envText)
	}
}

func TestExecuteUninstallKeepSTT(t *testing.T) {
	home, opts, _ := setupUninstallFixture(t)
	opts.keepConfig = true
	opts.keepSTT = true

	if err := executeUninstall(context.Background(), opts); err != nil {
		t.Fatalf("executeUninstall error: %v", err)
	}

	assertExists(t, filepath.Join(home, ".local", "bin", "remote-cli-harness"), false)
	assertExists(t, filepath.Join(home, ".local", "bin", "typhoon-asr"), true)
	assertExists(t, filepath.Join(home, ".local", "share", "typhoon-asr"), true)

	envBytes, err := os.ReadFile(filepath.Join(home, ".config", "remote-cli-harness", ".env"))
	if err != nil {
		t.Fatalf("read .env: %v", err)
	}
	if !strings.Contains(string(envBytes), "STT_BIN=") {
		t.Fatalf("expected STT_BIN preserved when --keep-stt is set")
	}
}

func TestExecuteUninstallInteractivePrompt(t *testing.T) {
	home, opts, _ := setupUninstallFixture(t)
	opts.isTerminal = true
	opts.stdin = strings.NewReader("n\n")

	if err := executeUninstall(context.Background(), opts); err != nil {
		t.Fatalf("executeUninstall error: %v", err)
	}
	assertExists(t, filepath.Join(home, ".config", "remote-cli-harness"), true)

	home2, opts2, _ := setupUninstallFixture(t)
	opts2.isTerminal = true
	opts2.stdin = strings.NewReader("\n")

	if err := executeUninstall(context.Background(), opts2); err != nil {
		t.Fatalf("executeUninstall error: %v", err)
	}
	assertExists(t, filepath.Join(home2, ".config", "remote-cli-harness"), false)
}

func TestExecuteUninstallDockerRefused(t *testing.T) {
	home, opts, _ := setupUninstallFixture(t)
	dockerEnv := filepath.Join(home, ".dockerenv")
	if err := os.WriteFile(dockerEnv, nil, 0o600); err != nil {
		t.Fatalf("write dockerenv: %v", err)
	}
	opts.dockerEnvPath = dockerEnv

	err := executeUninstall(context.Background(), opts)
	if err == nil || !strings.Contains(err.Error(), "Docker") {
		t.Fatalf("expected Docker refusal error, got %v", err)
	}
}

func TestRunUninstallRejectsConflictingFlags(t *testing.T) {
	err := runUninstall(context.Background(), []string{"--purge", "--keep-config"})
	if err == nil || !strings.Contains(err.Error(), "cannot specify both") {
		t.Fatalf("expected conflicting flags error, got %v", err)
	}
}
