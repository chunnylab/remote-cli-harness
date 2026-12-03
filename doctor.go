package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type doctorOptions struct {
	envPath       string
	apiBase       string
	dockerEnvPath string
	httpClient    *http.Client
	stdout        io.Writer
	lookPath      func(string) (string, error)
	runCmd        func(context.Context, string, ...string) (string, error)
}

type doctorCheck struct {
	level  string // "OK", "WARN", "FAIL"
	name   string
	detail string
}

func runDoctor(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	envPath := fs.String("env", defaultEnvPath(), "Path to .env configuration file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	opts := doctorOptions{
		envPath:       *envPath,
		dockerEnvPath: "/.dockerenv",
		httpClient:    &http.Client{Timeout: 8 * time.Second},
		stdout:        os.Stdout,
		lookPath:      exec.LookPath,
		runCmd: func(ctx context.Context, name string, args ...string) (string, error) {
			b, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
			return strings.TrimSpace(string(b)), err
		},
	}
	return executeDoctor(ctx, opts)
}

func executeDoctor(ctx context.Context, opts doctorOptions) error {
	out := opts.stdout
	if out == nil {
		out = io.Discard
	}

	var checks []doctorCheck
	add := func(level, name, detail string) {
		checks = append(checks, doctorCheck{level: level, name: name, detail: detail})
	}

	// 1. Config & .env
	_, envErr := os.Stat(opts.envPath)
	envVals := readEnvMap(opts.envPath)
	token := strings.TrimSpace(envVals["TELEGRAM_BOT_TOKEN"])
	if envErr != nil {
		add("FAIL", "config", fmt.Sprintf("%s not found (run 'remote-cli-harness setup')", opts.envPath))
	} else if token == "" {
		add("FAIL", "config", fmt.Sprintf("TELEGRAM_BOT_TOKEN is empty in %s", opts.envPath))
	} else {
		add("OK", "config", fmt.Sprintf("%s loaded", opts.envPath))
	}

	allowedRaw := strings.TrimSpace(envVals["TELEGRAM_ALLOWED_CHAT_IDS"])
	if allowedRaw == "" {
		add("WARN", "allowed-chats", "TELEGRAM_ALLOWED_CHAT_IDS is empty (send /whoami in Telegram to find your Chat ID)")
	} else {
		add("OK", "allowed-chats", allowedRaw)
	}

	// 2. tmux
	if opts.lookPath != nil {
		if p, err := opts.lookPath("tmux"); err != nil {
			add("FAIL", "tmux", "tmux not found in PATH")
		} else {
			add("OK", "tmux", p)
		}
	}

	// 3. Service / runtime
	if opts.dockerEnvPath != "" {
		if _, err := os.Stat(opts.dockerEnvPath); err == nil {
			add("OK", "service", "running inside Docker")
		} else {
			checkSystemdService(ctx, opts, add)
		}
	} else {
		checkSystemdService(ctx, opts, add)
	}

	// 4. Optional STT
	checkSTTSetup(envVals, opts, add)

	// 5. Telegram API & Group Topics
	if token != "" {
		app := &App{
			cfg:        &Config{TelegramToken: token},
			httpClient: opts.httpClient,
			apiBase:    opts.apiBase,
		}
		if app.httpClient == nil {
			app.httpClient = &http.Client{Timeout: 8 * time.Second}
		}
		meRaw, err := app.tgAPI(ctx, "getMe", nil)
		if err != nil {
			add("FAIL", "telegram", fmt.Sprintf("getMe failed: %v", err))
		} else {
			var me struct {
				Result struct {
					Username string `json:"username"`
				} `json:"result"`
			}
			_ = json.Unmarshal(meRaw, &me)
			if me.Result.Username != "" {
				add("OK", "telegram", "@"+me.Result.Username)
			} else {
				add("OK", "telegram", "bot token valid")
			}

			for _, id := range parseDoctorChatIDs(allowedRaw) {
				if id >= 0 {
					continue
				}
				chatRaw, err := app.tgAPI(ctx, "getChat", map[string]any{"chat_id": id})
				if err != nil {
					add("WARN", fmt.Sprintf("chat:%d", id), fmt.Sprintf("getChat failed: %v", err))
					continue
				}
				var resp struct {
					Result tgChat `json:"result"`
				}
				if err := json.Unmarshal(chatRaw, &resp); err != nil {
					add("WARN", fmt.Sprintf("chat:%d", id), fmt.Sprintf("invalid getChat response: %v", err))
					continue
				}
				if resp.Result.IsForum {
					add("OK", fmt.Sprintf("chat:%d", id), "Topics (forum) enabled")
				} else {
					add("FAIL", fmt.Sprintf("chat:%d", id), "Topics disabled (enable Topics in Group Settings -> Manage Group)")
				}
			}
		}
	}

	failures := 0
	for _, c := range checks {
		fmt.Fprintf(out, "[%-4s] %-14s %s\n", c.level, c.name, c.detail)
		if c.level == "FAIL" {
			failures++
		}
	}
	if failures > 0 {
		return fmt.Errorf("%d check(s) failed", failures)
	}
	return nil
}

func checkSystemdService(ctx context.Context, opts doctorOptions, add func(string, string, string)) {
	if opts.lookPath == nil || opts.runCmd == nil {
		return
	}
	if _, err := opts.lookPath("systemctl"); err != nil {
		add("WARN", "service", "systemctl not found (manual run mode)")
		return
	}
	state, err := opts.runCmd(ctx, "systemctl", "--user", "is-active", "remote-cli-harness.service")
	if err == nil && state == "active" {
		add("OK", "service", "remote-cli-harness.service is active")
		return
	}
	if state == "" {
		state = "inactive"
	}
	add("WARN", "service", fmt.Sprintf("remote-cli-harness.service is %s", state))
}

func checkSTTSetup(envVals map[string]string, opts doctorOptions, add func(string, string, string)) {
	sttBin := strings.TrimSpace(envVals["STT_BIN"])
	sttModel := strings.TrimSpace(envVals["STT_MODEL"])
	sttCmd := strings.TrimSpace(envVals["STT_CMD"])

	if sttBin == "" && sttModel == "" && sttCmd == "" {
		add("OK", "stt", "not configured (optional)")
		return
	}
	if sttCmd != "" {
		add("OK", "stt", "custom STT_CMD configured")
		return
	}
	if sttBin == "" {
		add("WARN", "stt", "STT_MODEL is set but STT_BIN is empty")
		return
	}
	if _, err := os.Stat(sttBin); err != nil {
		add("WARN", "stt", fmt.Sprintf("STT_BIN not found at %s", sttBin))
		return
	}
	if sttModel != "" {
		if _, err := os.Stat(sttModel); err != nil {
			add("WARN", "stt", fmt.Sprintf("STT_MODEL not found at %s", sttModel))
			return
		}
	}
	if opts.lookPath != nil {
		if _, err := opts.lookPath("ffmpeg"); err != nil {
			add("WARN", "stt", "ffmpeg not found in PATH (required for voice STT)")
			return
		}
	}
	add("OK", "stt", sttBin)
}

func parseDoctorChatIDs(raw string) []int64 {
	var ids []int64
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if id, err := strconv.ParseInt(part, 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

func runStatus(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}

	envPath := defaultEnvPath()
	envState := "missing"
	if _, err := os.Stat(envPath); err == nil {
		envState = "found"
	}
	fmt.Printf("Version: %s\n", currentCommit())
	fmt.Printf("Config:  %s (%s)\n", envPath, envState)

	if _, err := os.Stat("/.dockerenv"); err == nil {
		fmt.Println("Service: running inside Docker")
		return nil
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		fmt.Println("Service: systemctl not available")
		return nil
	}

	cmd := exec.CommandContext(ctx, "systemctl", "--user", "status", "remote-cli-harness.service", "--no-pager")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		// systemctl status returns exit code 3 when the service is inactive/stopped.
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 3 {
			return nil
		}
		return err
	}
	return nil
}

func runLogs(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	lines := fs.Int("n", 50, "Number of recent log lines to show")
	follow := fs.Bool("f", false, "Follow log output")
	followLong := fs.Bool("follow", false, "Follow log output")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if _, err := os.Stat("/.dockerenv"); err == nil {
		return fmt.Errorf("running inside Docker; view logs from the host with: docker compose logs -f")
	}
	if _, err := exec.LookPath("journalctl"); err != nil {
		return fmt.Errorf("journalctl not found in PATH")
	}

	jargs := []string{"--user", "-u", "remote-cli-harness.service", "-n", strconv.Itoa(*lines), "--no-pager"}
	if *follow || *followLong {
		jargs = append(jargs, "-f")
	}
	cmd := exec.CommandContext(ctx, "journalctl", jargs...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func runRestart(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("restart", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}

	if _, err := os.Stat("/.dockerenv"); err == nil {
		return fmt.Errorf("running inside Docker; restart from the host with: docker compose restart")
	}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return fmt.Errorf("systemctl not found in PATH")
	}

	cmd := exec.CommandContext(ctx, "systemctl", "--user", "restart", "remote-cli-harness.service")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}
	fmt.Println("[remote-cli-harness] Service restarted.")
	return nil
}
