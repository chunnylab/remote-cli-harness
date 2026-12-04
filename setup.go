package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type setupIO struct {
	in         *bufio.Reader
	out        io.Writer
	httpClient *http.Client
	apiBase    string
	detectTmux func(context.Context) []string
	restartSvc func(context.Context) error
	pauseSvc   func(context.Context) func()
}

func defaultEnvPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ".env"
	}
	return filepath.Join(home, ".config", "remote-cli-harness", ".env")
}

func readEnvMap(path string) map[string]string {
	vals := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		return vals
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		vals[k] = v
	}
	return vals
}

func writeEnvFile(path string, vals map[string]string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	content := formatEnvFile(vals)
	tmp, err := os.CreateTemp(dir, ".env.tmp.*")
	if err != nil {
		return fmt.Errorf("create temp env file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := io.WriteString(tmp, content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func formatEnvFile(vals map[string]string) string {
	get := func(k string) string { return strings.TrimSpace(vals[k]) }
	var b strings.Builder
	b.WriteString("# Telegram Bot (Required)\n")
	fmt.Fprintf(&b, "TELEGRAM_BOT_TOKEN=%s\n", get("TELEGRAM_BOT_TOKEN"))
	b.WriteString("# Comma-separated Telegram chat IDs allowed to talk to this bot.\n")
	fmt.Fprintf(&b, "TELEGRAM_ALLOWED_CHAT_IDS=%s\n\n", get("TELEGRAM_ALLOWED_CHAT_IDS"))
	b.WriteString("# Remote CLI Harness Settings (/sessions /attach /close /active /peek /send /unlock /lock)\n")
	b.WriteString("# Harness programs allowed to receive input without MFA (/unlock), comma-separated.\n")
	fmt.Fprintf(&b, "SAY_PROGRAMS=%s\n", get("SAY_PROGRAMS"))
	b.WriteString("# How long one /unlock lasts, in minutes (1-120).\n")
	fmt.Fprintf(&b, "UNLOCK_MINUTES=%s\n", get("UNLOCK_MINUTES"))
	b.WriteString("# Base32 key for your authenticator app (TOTP MFA). Empty disables /unlock.\n")
	fmt.Fprintf(&b, "TOTP_SECRET=%s\n", get("TOTP_SECRET"))
	b.WriteString("# Optional fallback Telegram topic ID when dynamic topic creation is unavailable.\n")
	fmt.Fprintf(&b, "WATCH_TOPIC_ID=%s\n", get("WATCH_TOPIC_ID"))

	known := map[string]bool{
		"TELEGRAM_BOT_TOKEN":        true,
		"TELEGRAM_ALLOWED_CHAT_IDS": true,
		"SAY_PROGRAMS":              true,
		"UNLOCK_MINUTES":            true,
		"TOTP_SECRET":               true,
		"WATCH_TOPIC_ID":            true,
	}
	sttKeys := []string{"STT_BIN", "STT_MODEL", "STT_KEYWORDS", "STT_CHUNK_SECONDS", "STT_CMD"}
	wroteSTT := false
	for _, k := range sttKeys {
		known[k] = true
		if v := get(k); v != "" {
			if !wroteSTT {
				b.WriteString("\n# Voice STT\n")
				wroteSTT = true
			}
			fmt.Fprintf(&b, "%s=%s\n", k, v)
		}
	}
	var extra []string
	for k, v := range vals {
		if !known[k] && strings.TrimSpace(v) != "" {
			extra = append(extra, k)
		}
	}
	if len(extra) > 0 {
		sort.Strings(extra)
		b.WriteString("\n# Additional settings\n")
		for _, k := range extra {
			fmt.Fprintf(&b, "%s=%s\n", k, get(k))
		}
	}
	return b.String()
}

func maskSecret(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "(not set)"
	}
	if len(s) <= 8 {
		return "****"
	}
	return s[:4] + "..." + s[len(s)-4:]
}

func generateTOTPSecret() (string, error) {
	var raw [20]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw[:]), nil
}

func validateChatIDs(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	var out []string
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			return "", fmt.Errorf("invalid chat ID %q (must be a numeric ID)", part)
		}
		out = append(out, strconv.FormatInt(id, 10))
	}
	return strings.Join(out, ","), nil
}

func (s *setupIO) prompt(label string) (string, error) {
	fmt.Fprint(s.out, label)
	line, err := s.in.ReadString('\n')
	if err != nil && errors.Is(err, io.EOF) && line != "" {
		return strings.TrimSpace(line), nil
	}
	if err != nil {
		// Without this an empty answer loops forever when stdin is closed, such as in docker compose run without -it.
		return "", fmt.Errorf("setup needs an interactive terminal (stdin closed): %w", err)
	}
	return strings.TrimSpace(line), nil
}

func (s *setupIO) tgCall(ctx context.Context, token, method string, payload any) ([]byte, error) {
	base := s.apiBase
	if base == "" {
		base = "https://api.telegram.org"
	}
	endpoint := fmt.Sprintf("%s/bot%s/%s", strings.TrimRight(base, "/"), token, method)
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := s.httpClient
	if client == nil {
		client = &http.Client{Timeout: 25 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, unwrapURLError(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		return data, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return data, nil
}

func (s *setupIO) verifyToken(ctx context.Context, token string) (username, firstName string, err error) {
	data, err := s.tgCall(ctx, token, "getMe", nil)
	if err != nil {
		return "", "", err
	}
	var resp struct {
		OK     bool `json:"ok"`
		Result struct {
			Username  string `json:"username"`
			FirstName string `json:"first_name"`
		} `json:"result"`
	}
	if err := json.Unmarshal(data, &resp); err != nil || !resp.OK {
		return "", "", errors.New("unexpected response from Telegram getMe")
	}
	return resp.Result.Username, resp.Result.FirstName, nil
}

func (s *setupIO) detectChatIDPaused(ctx context.Context, token, botUsername string) (int64, string, error) {
	if s.pauseSvc != nil {
		restore := s.pauseSvc(ctx)
		defer restore()
	}
	return s.detectChatID(ctx, token, botUsername)
}

func (s *setupIO) detectChatID(ctx context.Context, token, botUsername string) (int64, string, error) {
	target := "your bot"
	if botUsername != "" {
		target = "@" + botUsername
	}
	fmt.Fprintf(s.out, "Waiting for a message to %s in Telegram (send /whoami or any text in the group; timeout 60s)...\n", target)

	pollCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	var offset int64
	for {
		if pollCtx.Err() != nil {
			return 0, "", errors.New("timed out waiting for a Telegram message")
		}
		data, err := s.tgCall(pollCtx, token, "getUpdates", map[string]any{
			"offset":          offset,
			"timeout":         15,
			"allowed_updates": []string{"message"},
		})
		if err != nil {
			if pollCtx.Err() != nil {
				return 0, "", errors.New("timed out waiting for a Telegram message")
			}
			return 0, "", err
		}
		var resp struct {
			OK     bool `json:"ok"`
			Result []struct {
				UpdateID int64 `json:"update_id"`
				Message  *struct {
					Chat struct {
						ID        int64  `json:"id"`
						Type      string `json:"type"`
						Title     string `json:"title"`
						Username  string `json:"username"`
						FirstName string `json:"first_name"`
					} `json:"chat"`
				} `json:"message"`
			} `json:"result"`
		}
		if err := json.Unmarshal(data, &resp); err != nil || !resp.OK {
			continue
		}
		for i := len(resp.Result) - 1; i >= 0; i-- {
			upd := resp.Result[i]
			if upd.UpdateID >= offset {
				offset = upd.UpdateID + 1
			}
			if upd.Message != nil && upd.Message.Chat.ID != 0 {
				c := upd.Message.Chat
				label := c.Title
				if label == "" && c.Username != "" {
					label = "@" + c.Username
				}
				if label == "" {
					label = c.FirstName
				}
				if c.Type != "" {
					label = fmt.Sprintf("%s (%s)", label, c.Type)
				}
				// Advance offset once so the next daemon start does not replay this update.
				_, _ = s.tgCall(pollCtx, token, "getUpdates", map[string]any{
					"offset":  offset,
					"timeout": 0,
				})
				return c.ID, strings.TrimSpace(label), nil
			}
		}
	}
}

func detectLocalTmuxPrograms(ctx context.Context) []string {
	tctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(tctx, "tmux", "list-panes", "-a", "-F", "#{pane_current_command}").Output()
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var progs []string
	for _, line := range strings.Split(string(out), "\n") {
		p := strings.TrimSpace(line)
		if p != "" && !seen[p] {
			seen[p] = true
			progs = append(progs, p)
		}
	}
	sort.Strings(progs)
	return progs
}

func restartSystemdService(ctx context.Context) error {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return errors.New("systemctl not found")
	}
	check := exec.CommandContext(ctx, "systemctl", "--user", "cat", "remote-cli-harness.service")
	if err := check.Run(); err != nil {
		return errors.New("remote-cli-harness.service is not installed")
	}
	cmd := exec.CommandContext(ctx, "systemctl", "--user", "restart", "remote-cli-harness.service")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func pauseSystemdService(ctx context.Context) func() {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return func() {}
	}
	if exec.CommandContext(ctx, "systemctl", "--user", "is-active", "--quiet", "remote-cli-harness.service").Run() != nil {
		return func() {}
	}
	if exec.CommandContext(ctx, "systemctl", "--user", "stop", "remote-cli-harness.service").Run() != nil {
		return func() {}
	}
	return func() {
		_ = exec.Command("systemctl", "--user", "start", "remote-cli-harness.service").Run()
	}
}

func runSetup(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	envPath := fs.String("env", defaultEnvPath(), "Path to .env configuration file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ioCfg := &setupIO{
		in:         bufio.NewReader(os.Stdin),
		out:        os.Stdout,
		httpClient: &http.Client{Timeout: 25 * time.Second},
		detectTmux: detectLocalTmuxPrograms,
		restartSvc: restartSystemdService,
		pauseSvc:   pauseSystemdService,
	}
	return ioCfg.run(ctx, *envPath)
}

func runDetectChatID(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("detect-chat-id", flag.ContinueOnError)
	envPath := fs.String("env", defaultEnvPath(), "Path to .env configuration file")
	save := fs.Bool("save", false, "Save detected Chat ID to .env without prompting")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ioCfg := &setupIO{
		in:         bufio.NewReader(os.Stdin),
		out:        os.Stdout,
		httpClient: &http.Client{Timeout: 25 * time.Second},
		pauseSvc:   pauseSystemdService,
	}
	return ioCfg.runDetectChatID(ctx, *envPath, *save)
}

func appendChatID(existing, idStr string) string {
	var out []string
	seen := map[string]bool{}
	for _, part := range strings.Split(existing, ",") {
		p := strings.TrimSpace(part)
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	if !seen[idStr] {
		out = append(out, idStr)
	}
	return strings.Join(out, ",")
}

func (s *setupIO) runDetectChatID(ctx context.Context, envPath string, autoSave bool) error {
	if s.pauseSvc != nil {
		restore := s.pauseSvc(ctx)
		defer restore()
	}
	vals := readEnvMap(envPath)
	token := vals["TELEGRAM_BOT_TOKEN"]
	if token == "" {
		token = strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN"))
	}
	if token == "" {
		return fmt.Errorf("TELEGRAM_BOT_TOKEN is not set in %s (run 'remote-cli-harness setup' first)", envPath)
	}

	botUsername, _, err := s.verifyToken(ctx, token)
	if err != nil {
		return fmt.Errorf("verify bot token: %w", err)
	}

	fmt.Fprintf(s.out, "Add @%s to your Telegram Group as Admin (Manage Topics + Delete Messages).\n", botUsername)
	id, label, err := s.detectChatID(ctx, token, botUsername)
	if err != nil {
		return err
	}
	idStr := strconv.FormatInt(id, 10)
	fmt.Fprintf(s.out, "\nDetected: %s\nChat ID:  %s\n", label, idStr)

	saveIt := autoSave
	if !autoSave && s.in != nil {
		ans, err := s.prompt(fmt.Sprintf("Add %s to TELEGRAM_ALLOWED_CHAT_IDS in %s? [Y/n]: ", idStr, envPath))
		if err != nil {
			return err
		}
		saveIt = ans == "" || strings.EqualFold(ans, "y")
	}
	if saveIt {
		vals["TELEGRAM_ALLOWED_CHAT_IDS"] = appendChatID(vals["TELEGRAM_ALLOWED_CHAT_IDS"], idStr)
		if err := writeEnvFile(envPath, vals); err != nil {
			return err
		}
		fmt.Fprintf(s.out, "Saved TELEGRAM_ALLOWED_CHAT_IDS=%s to %s\n", vals["TELEGRAM_ALLOWED_CHAT_IDS"], envPath)
	}
	return nil
}

func (s *setupIO) run(ctx context.Context, envPath string) error {
	vals := readEnvMap(envPath)

	fmt.Fprintln(s.out, "remote-cli-harness interactive setup")
	fmt.Fprintf(s.out, "Config file: %s\n", envPath)
	fmt.Fprintln(s.out, "Press Enter to keep the current/default value shown in brackets.")
	fmt.Fprintln(s.out, "")

	// 1. Telegram Bot Token
	botUsername := ""
	for {
		cur := vals["TELEGRAM_BOT_TOKEN"]
		ans, err := s.prompt(fmt.Sprintf("1. Telegram Bot Token from @BotFather [%s]: ", maskSecret(cur)))
		if err != nil {
			return err
		}
		token := cur
		if ans != "" {
			token = ans
		}
		if token == "" {
			fmt.Fprintln(s.out, "   TELEGRAM_BOT_TOKEN is required. Get one from @BotFather in Telegram.")
			continue
		}
		fmt.Fprint(s.out, "   Verifying token with Telegram... ")
		uname, fname, err := s.verifyToken(ctx, token)
		if err != nil {
			fmt.Fprintf(s.out, "failed (%v)\n", err)
			retry, err := s.prompt("   Try a different token? [Y/n]: ")
			if err != nil {
				return err
			}
			if retry == "" || strings.EqualFold(retry, "y") {
				continue
			}
		} else {
			botUsername = uname
			fmt.Fprintf(s.out, "OK (@%s / %s)\n", uname, fname)
			if _, err := s.tgCall(ctx, token, "setMyCommands", map[string]any{"commands": botCommands()}); err == nil {
				fmt.Fprintln(s.out, "   Registered bot slash-command menu.")
			}
		}
		vals["TELEGRAM_BOT_TOKEN"] = token
		break
	}

	// 2. Allowed Chat IDs
	for {
		cur := vals["TELEGRAM_ALLOWED_CHAT_IDS"]
		hint := cur
		if hint == "" {
			hint = "auto"
		}
		ans, err := s.prompt(fmt.Sprintf("\n2. Allowed Telegram Chat ID(s) (Group Chat ID recommended for multi-session Topics, or 'auto' to detect) [%s]: ", hint))
		if err != nil {
			return err
		}
		chosen := cur
		if ans != "" {
			chosen = ans
		}
		if chosen == "" || strings.EqualFold(chosen, "auto") {
			id, label, err := s.detectChatIDPaused(ctx, vals["TELEGRAM_BOT_TOKEN"], botUsername)
			if err != nil {
				fmt.Fprintf(s.out, "   Auto-detect failed: %v\n", err)
				fmt.Fprintln(s.out, "   You can enter the numeric Chat ID manually, or press Enter to leave empty and use /whoami later.")
				manual, err := s.prompt("   Chat ID(s) (leave empty to skip): ")
				if err != nil {
					return err
				}
				cleaned, err := validateChatIDs(manual)
				if err != nil {
					fmt.Fprintf(s.out, "   %v\n", err)
					continue
				}
				vals["TELEGRAM_ALLOWED_CHAT_IDS"] = cleaned
				break
			}
			fmt.Fprintf(s.out, "   Detected Chat ID: %d (%s)\n", id, label)
			confirm, err := s.prompt("   Use this Chat ID? [Y/n]: ")
			if err != nil {
				return err
			}
			if confirm == "" || strings.EqualFold(confirm, "y") {
				vals["TELEGRAM_ALLOWED_CHAT_IDS"] = strconv.FormatInt(id, 10)
				break
			}
			continue
		}
		cleaned, err := validateChatIDs(chosen)
		if err != nil {
			fmt.Fprintf(s.out, "   %v\n", err)
			continue
		}
		vals["TELEGRAM_ALLOWED_CHAT_IDS"] = cleaned
		break
	}

	// 3. Allowed Harness Programs
	curProgs := vals["SAY_PROGRAMS"]
	if curProgs == "" {
		curProgs = "claude,agy"
	}
	if s.detectTmux != nil {
		if progs := s.detectTmux(ctx); len(progs) > 0 {
			fmt.Fprintf(s.out, "\n   Running tmux pane programs detected: %s\n", strings.Join(progs, ", "))
		}
	}
	ansProgs, err := s.prompt(fmt.Sprintf("3. Allowed harness programs without /unlock [%s]: ", curProgs))
	if err != nil {
		return err
	}
	if ansProgs != "" {
		vals["SAY_PROGRAMS"] = strings.Join(parseList(ansProgs, "claude"), ",")
	} else {
		vals["SAY_PROGRAMS"] = curProgs
	}

	// 4. TOTP MFA Secret and Unlock Duration
	curTOTP := vals["TOTP_SECRET"]
	generatedTOTP := ""
	if curTOTP != "" {
		ansTOTP, err := s.prompt(fmt.Sprintf("\n4. TOTP MFA secret for /unlock [%s] (Enter=keep, 'new'=generate, 'off'=disable): ", maskSecret(curTOTP)))
		if err != nil {
			return err
		}
		switch strings.ToLower(ansTOTP) {
		case "":
			// keep existing
		case "off", "none":
			vals["TOTP_SECRET"] = ""
		case "new":
			sec, err := generateTOTPSecret()
			if err != nil {
				return err
			}
			vals["TOTP_SECRET"] = sec
			generatedTOTP = sec
		default:
			vals["TOTP_SECRET"] = ansTOTP
		}
	} else {
		ansTOTP, err := s.prompt("\n4. Generate a TOTP MFA secret for /unlock (for plain shells)? [Y/n]: ")
		if err != nil {
			return err
		}
		if ansTOTP == "" || strings.EqualFold(ansTOTP, "y") {
			sec, err := generateTOTPSecret()
			if err != nil {
				return err
			}
			vals["TOTP_SECRET"] = sec
			generatedTOTP = sec
		}
	}

	curMins := vals["UNLOCK_MINUTES"]
	if curMins == "" {
		curMins = "10"
	}
	for {
		ansMins, err := s.prompt(fmt.Sprintf("   Unlock duration in minutes (1-120) [%s]: ", curMins))
		if err != nil {
			return err
		}
		chosen := curMins
		if ansMins != "" {
			chosen = ansMins
		}
		n, err := strconv.Atoi(chosen)
		if err != nil || n < 1 || n > 120 {
			fmt.Fprintln(s.out, "   Please enter a number between 1 and 120.")
			continue
		}
		vals["UNLOCK_MINUTES"] = strconv.Itoa(n)
		break
	}

	// 5. Optional Fallback Topic ID
	curTopic := vals["WATCH_TOPIC_ID"]
	topicHint := curTopic
	if topicHint == "" {
		topicHint = "empty for auto-topic / main chat"
	}
	for {
		ansTopic, err := s.prompt(fmt.Sprintf("\n5. Optional fallback Topic ID [%s] ('clear' to empty): ", topicHint))
		if err != nil {
			return err
		}
		if strings.EqualFold(ansTopic, "clear") {
			vals["WATCH_TOPIC_ID"] = ""
			break
		}
		chosen := curTopic
		if ansTopic != "" {
			chosen = ansTopic
		}
		if chosen == "" {
			vals["WATCH_TOPIC_ID"] = ""
			break
		}
		if n, err := strconv.ParseInt(chosen, 10, 64); err != nil || n < 0 {
			fmt.Fprintln(s.out, "   Topic ID must be a positive number or empty.")
			continue
		}
		vals["WATCH_TOPIC_ID"] = chosen
		break
	}

	// Save .env
	if err := writeEnvFile(envPath, vals); err != nil {
		return err
	}
	fmt.Fprintf(s.out, "\nSaved configuration to %s (mode 0600).\n", envPath)

	if generatedTOTP != "" {
		uri := fmt.Sprintf("otpauth://totp/remote-cli-harness?secret=%s&issuer=remote-cli-harness", generatedTOTP)
		fmt.Fprintln(s.out, "\nAdd this TOTP secret to your authenticator app (Google Authenticator, 1Password, Bitwarden, Authy):")
		fmt.Fprintf(s.out, "  Secret: %s\n", generatedTOTP)
		fmt.Fprintf(s.out, "  URI:    %s\n", uri)
		if qr, err := renderTerminalQR(uri); err == nil {
			fmt.Fprintln(s.out, "")
			fmt.Fprintln(s.out, qr)
		}
	}

	// Offer to restart systemd user service (skip inside Docker containers)
	if _, err := os.Stat("/.dockerenv"); err != nil && s.restartSvc != nil {
		ansRestart, err := s.prompt("\nRestart remote-cli-harness systemd user service now? [Y/n]: ")
		if err == nil && (ansRestart == "" || strings.EqualFold(ansRestart, "y")) {
			if err := s.restartSvc(ctx); err != nil {
				fmt.Fprintf(s.out, "Could not restart service automatically (%v).\n", err)
				fmt.Fprintln(s.out, "Start the bot manually with: remote-cli-harness")
			} else {
				fmt.Fprintln(s.out, "Restarted remote-cli-harness.service.")
			}
		}
	}

	fmt.Fprintln(s.out, "\nSetup complete. Open Telegram and send /sessions to your bot.")
	return nil
}
