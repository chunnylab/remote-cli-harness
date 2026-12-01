package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	tmuxremote "github.com/chunnylab/tmux-remote"
)

const defaultMCPOnlyToolsets = "google-workspace,memory,todo,session_search"

const mandatoryTurnSuffix = "\n\n[กติกาบังคับ: ใช้เฉพาะเครื่องมือ MCP (mcp__google_workspace__*) เท่านั้น ห้ามใช้ CLI หรือเรียก API ตรง และต้องปิดท้ายคำตอบด้วยบล็อก [THOUGHT_LOG] วิธีคิด: ... วิธีจัดการ: ... [/THOUGHT_LOG] เสมอ]"

type Config struct {
	TelegramToken   string
	AllowedChatIDs  map[int64]bool
	DefaultChatID   int64
	HermesBin       string
	WorkspaceDir    string
	ReasoningLevel  string
	Toolsets        string
	SayPrograms     []string
	UnlockMinutes   int
	TOTPSecret      string
	WatchTopicID    int64
	TimeoutSec      int
	CronTimes       []string
	CronPrompt      string
	IMAPHost        string
	IMAPEmail       string
	IMAPAppPassword string
	RulesPath       string
	StatePath       string
	LogDir          string
	HermesStateDB   string
}

type PendingApproval struct {
	ID        string
	ChatID    int64
	Action    string
	CreatedAt time.Time
}

type App struct {
	cfg           *Config
	httpClient    *http.Client
	startTime     time.Time
	hermesMu      sync.Mutex
	sessionMu     sync.Mutex
	hasSession    bool
	reasoningMu   sync.RWMutex
	reasoning     string
	approvalsMu   sync.Mutex
	approvals     map[string]*PendingApproval
	imapStatusMu  sync.RWMutex
	imapStatus    string
	lastCronFired map[string]string // "HH:MM" -> "YYYY-MM-DD"
	store         *notifiedStore
	logger        *decisionLogger
	remote        *tmuxremote.Service
}

var approvalRe = regexp.MustCompile(`(?s)\[APPROVAL_REQUIRED\]\s*(.*?)\s*\[/APPROVAL_REQUIRED\]`)

func loadEnvFile(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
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
		v = strings.TrimSpace(v)
		v = strings.Trim(v, `"'`)
		if os.Getenv(k) == "" {
			_ = os.Setenv(k, v)
		}
	}
}

func loadConfig() *Config {
	home, _ := os.UserHomeDir()
	loadEnvFile(filepath.Join(home, ".config", "remote-cli-harness", ".env"))
	loadEnvFile(".env")

	cfg := &Config{
		TelegramToken:   strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN")),
		AllowedChatIDs:  make(map[int64]bool),
		HermesBin:       strings.TrimSpace(os.Getenv("HERMES_BIN")),
		ReasoningLevel:  strings.TrimSpace(os.Getenv("HERMES_REASONING")),
		Toolsets:        strings.TrimSpace(os.Getenv("HERMES_TOOLSETS")),
		SayPrograms:     parseList(os.Getenv("SAY_PROGRAMS"), "claude"),
		UnlockMinutes:   envInt("UNLOCK_MINUTES"),
		TOTPSecret:      strings.TrimSpace(os.Getenv("TOTP_SECRET")),
		WatchTopicID:    envInt64("WATCH_TOPIC_ID"),
		TimeoutSec:      180,
		CronPrompt:      strings.TrimSpace(os.Getenv("CRON_PROMPT")),
		IMAPHost:        strings.TrimSpace(os.Getenv("IMAP_HOST")),
		IMAPEmail:       strings.TrimSpace(os.Getenv("IMAP_EMAIL")),
		IMAPAppPassword: strings.TrimSpace(os.Getenv("IMAP_APP_PASSWORD")),
		RulesPath:       strings.TrimSpace(os.Getenv("RULES_PATH")),
		LogDir:          strings.TrimSpace(os.Getenv("LOG_DIR")),
		HermesStateDB:   filepath.Join(home, ".hermes", "state.db"),
	}
	if cfg.HermesBin == "" {
		cfg.HermesBin = filepath.Join(home, ".local", "bin", "hermes")
	} else {
		cfg.HermesBin = expandHome(cfg.HermesBin, home)
	}
	if v := strings.TrimSpace(os.Getenv("WATCH_TOPIC_ID")); v != "" && cfg.WatchTopicID == 0 {
		log.Printf("WATCH_TOPIC_ID=%q is not a number: /watch will show in the main conversation", v)
	}
	cfg.WorkspaceDir = filepath.Join(home, ".config", "remote-cli-harness", "workspace")
	_ = os.MkdirAll(cfg.WorkspaceDir, 0700)
	if cfg.ReasoningLevel == "" {
		cfg.ReasoningLevel = "low"
	}
	if cfg.Toolsets == "" {
		cfg.Toolsets = defaultMCPOnlyToolsets
	}
	if v := os.Getenv("HERMES_TIMEOUT_SEC"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 10 {
			cfg.TimeoutSec = n
		}
	}
	if cfg.CronPrompt == "" {
		cfg.CronPrompt = "สรุปอีเมลใหม่ที่ยังไม่ได้อ่าน (สำหรับโปรโมชันและ newsletter ให้ใช้ MCP Archive หรือลบลง Trash ทันที) และตารางนัดหมาย Google Calendar วันนี้แบบกระชับ"
	}
	if v := strings.TrimSpace(os.Getenv("CRON_TIMES")); v != "" {
		for _, t := range strings.Split(v, ",") {
			t = strings.TrimSpace(t)
			if t != "" {
				cfg.CronTimes = append(cfg.CronTimes, t)
			}
		}
	}
	if v := strings.TrimSpace(os.Getenv("TELEGRAM_ALLOWED_CHAT_IDS")); v != "" {
		for _, part := range strings.Split(v, ",") {
			part = strings.TrimSpace(part)
			if id, err := strconv.ParseInt(part, 10, 64); err == nil {
				cfg.AllowedChatIDs[id] = true
				if cfg.DefaultChatID == 0 {
					cfg.DefaultChatID = id
				}
			}
		}
	}
	if cfg.IMAPHost == "" {
		cfg.IMAPHost = "imap.gmail.com:993"
	}
	if cfg.RulesPath == "" {
		cfg.RulesPath = filepath.Join(home, ".config", "remote-cli-harness", "rules.json")
	} else {
		cfg.RulesPath = expandHome(cfg.RulesPath, home)
	}
	cfg.StatePath = filepath.Join(home, ".config", "remote-cli-harness", "notified.json")
	if cfg.LogDir == "" {
		cfg.LogDir = filepath.Join(home, ".config", "remote-cli-harness", "logs")
	} else {
		cfg.LogDir = expandHome(cfg.LogDir, home)
	}
	return cfg
}

// expandHome resolves a leading "~" or "~/" against home so .env paths are portable.
func expandHome(path, home string) string {
	if home == "" {
		return path
	}
	if path == "~" {
		return home
	}
	if strings.HasPrefix(path, "~/") {
		return filepath.Join(home, path[2:])
	}
	return path
}

// envInt reads a whole-number setting. Unset or unreadable means zero.
func envInt(key string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(os.Getenv(key)))
	return n
}

// envInt64 reads a whole-number setting. Unset or unreadable means zero.
func envInt64(key string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(os.Getenv(key)), 10, 64)
	return n
}

// parseList reads a comma-separated setting. Empty means the single default.
func parseList(v string, fallback ...string) []string {
	out := []string{}
	for _, item := range strings.Split(v, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	if len(out) == 0 {
		return fallback
	}
	return out
}

// newRemote builds the tmux part of this bot from the same .env.
func newRemote(cfg *Config, host tmuxremote.Telegram) (*tmuxremote.Service, error) {
	return tmuxremote.New(tmuxremote.Config{
		AgentPrograms: cfg.SayPrograms,
		UnlockMinutes: cfg.UnlockMinutes,
		TOTPSecret:    cfg.TOTPSecret,
		StreamTopicID: cfg.WatchTopicID,
	}, host)
}

func main() {
	checkInbox := flag.Bool("check-inbox", false, "list unread emails and whether each was already notified, then exit (read-only, no Telegram)")
	flag.Parse()
	cfg := loadConfig()

	store, storeExisted, err := openStore(cfg.StatePath)
	if err != nil {
		log.Printf("notified store %s unreadable, reseeding: %v", cfg.StatePath, err)
	}
	if *checkInbox {
		runCheckInbox(cfg, store)
		return
	}
	if cfg.TelegramToken == "" {
		log.Fatal("TELEGRAM_BOT_TOKEN is required (set in ~/.config/remote-cli-harness/.env)")
	}

	app := &App{
		cfg:           cfg,
		httpClient:    &http.Client{Timeout: 45 * time.Second},
		startTime:     time.Now(),
		hasSession:    false,
		reasoning:     cfg.ReasoningLevel,
		approvals:     make(map[string]*PendingApproval),
		imapStatus:    "disabled",
		lastCronFired: make(map[string]string),
		store:         store,
		logger:        newDecisionLogger(cfg.LogDir, cfg.HermesStateDB),
	}
	remote, err := newRemote(cfg, app)
	if err != nil {
		log.Fatal(err)
	}
	app.remote = remote

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.Printf("remote-cli-harness started (hermes=%s, reasoning=%s, toolsets=%s, allowed_chats=%d, cron=%v, logs=%s)",
		cfg.HermesBin, cfg.ReasoningLevel, cfg.Toolsets, len(cfg.AllowedChatIDs), cfg.CronTimes, cfg.LogDir)

	if !storeExisted && cfg.IMAPEmail != "" && cfg.IMAPAppPassword != "" {
		app.seedStore(ctx)
	}
	if len(cfg.CronTimes) > 0 && cfg.DefaultChatID != 0 {
		go app.runCronLoop(ctx)
	}
	if cfg.IMAPEmail != "" && cfg.IMAPAppPassword != "" && cfg.DefaultChatID != 0 {
		go app.runIMAPWatcher(ctx)
	}

	app.runTelegramLoop(ctx)
	log.Println("remote-cli-harness stopped cleanly")
}

// --- Hermes On-Demand Runner ---

func (a *App) buildHermesArgs(reasoning string, shouldContinue bool, prompt string) []string {
	args := []string{"--in", a.cfg.WorkspaceDir, "--reasoning", reasoning}
	if a.cfg.Toolsets != "" {
		args = append(args, "-t", a.cfg.Toolsets)
	}
	if shouldContinue {
		args = append(args, "--continue")
	}
	args = append(args, "-z", prompt+mandatoryTurnSuffix)
	return args
}

func (a *App) runHermes(ctx context.Context, prompt string, useSession bool) (string, error) {
	a.hermesMu.Lock()
	defer a.hermesMu.Unlock()

	a.reasoningMu.RLock()
	reasoning := a.reasoning
	a.reasoningMu.RUnlock()

	runCtx, cancel := context.WithTimeout(ctx, time.Duration(a.cfg.TimeoutSec)*time.Second)
	defer cancel()

	a.sessionMu.Lock()
	shouldContinue := useSession && a.hasSession
	a.sessionMu.Unlock()

	args := a.buildHermesArgs(reasoning, shouldContinue, prompt)
	cmd := exec.CommandContext(runCtx, a.cfg.HermesBin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err != nil && shouldContinue {
		lowErr := strings.ToLower(stderr.String())
		if strings.Contains(lowErr, "no session") || strings.Contains(lowErr, "resume") || strings.Contains(lowErr, "policy") {
			stdout.Reset()
			stderr.Reset()
			fallbackArgs := a.buildHermesArgs(reasoning, false, prompt)
			cmd = exec.CommandContext(runCtx, a.cfg.HermesBin, fallbackArgs...)
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			err = cmd.Run()
		}
	}
	out := strings.TrimSpace(stdout.String())
	if err != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("Hermes ทำงานเกินเวลา (%d วินาที)", a.cfg.TimeoutSec)
		}
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg == "" {
			errMsg = out
		}
		if errMsg == "" {
			errMsg = err.Error()
		}
		if len(errMsg) > 500 {
			errMsg = errMsg[len(errMsg)-500:]
		}
		return "", fmt.Errorf("Hermes error: %s", errMsg)
	}
	if useSession {
		a.sessionMu.Lock()
		a.hasSession = true
		a.sessionMu.Unlock()
	}
	if out == "" {
		return "(ไม่มีข้อความตอบกลับจาก Hermes)", nil
	}
	return out, nil
}

// --- Cron Loop ---

func (a *App) runCronLoop(ctx context.Context) {
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			hhmm := now.Format("15:04")
			today := now.Format("2006-01-02")
			for _, scheduled := range a.cfg.CronTimes {
				if scheduled == hhmm && a.lastCronFired[scheduled] != today {
					a.lastCronFired[scheduled] = today
					log.Printf("Cron triggered (%s)", scheduled)
					go a.runBrief(ctx, a.cfg.DefaultChatID, "⏰ สรุปรอบ "+scheduled)
				}
			}
		}
	}
}

// --- Telegram Bot Long-Polling ---

type tgUpdateResponse struct {
	OK     bool       `json:"ok"`
	Result []tgUpdate `json:"result"`
}

type tgUpdate struct {
	UpdateID      int64            `json:"update_id"`
	Message       *tgMessage       `json:"message"`
	CallbackQuery *tgCallbackQuery `json:"callback_query"`
}

type tgMessage struct {
	MessageID       int64  `json:"message_id"`
	MessageThreadID int64  `json:"message_thread_id"`
	Chat            tgChat `json:"chat"`
	Text            string `json:"text"`
}

type tgChat struct {
	ID int64 `json:"id"`
}

type tgCallbackQuery struct {
	ID      string     `json:"id"`
	Message *tgMessage `json:"message"`
	Data    string     `json:"data"`
}

func (a *App) tgAPI(ctx context.Context, method string, payload any) ([]byte, error) {
	endpoint := fmt.Sprintf("https://api.telegram.org/bot%s/%s", a.cfg.TelegramToken, method)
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
	resp, err := a.httpClient.Do(req)
	if err != nil {
		// The request URL carries the bot token, so drop it before the error
		// reaches the journal.
		var uerr *url.Error
		if errors.As(err, &uerr) {
			err = uerr.Err
		}
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		return data, fmt.Errorf("telegram %s HTTP %d: %s", method, resp.StatusCode, string(data))
	}
	return data, nil
}

// Send and Edit satisfy tmuxremote.Telegram, which /watch needs to post into a
// topic and then edit its message in place.
func (a *App) Send(ctx context.Context, chatID, threadID int64, text string) (int64, error) {
	payload := map[string]any{"chat_id": chatID, "text": text}
	if threadID != 0 {
		payload["message_thread_id"] = threadID
	}
	data, err := a.tgAPI(ctx, "sendMessage", payload)
	if err != nil {
		return 0, err
	}
	var resp struct {
		Result struct {
			MessageID int64 `json:"message_id"`
		} `json:"result"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return 0, err
	}
	return resp.Result.MessageID, nil
}

func (a *App) Edit(ctx context.Context, chatID, messageID int64, text string) error {
	_, err := a.tgAPI(ctx, "editMessageText", map[string]any{
		"chat_id":    chatID,
		"message_id": messageID,
		"text":       text,
	})
	return err
}

func (a *App) Delete(ctx context.Context, chatID, messageID int64) error {
	_, err := a.tgAPI(ctx, "deleteMessage", map[string]any{
		"chat_id":    chatID,
		"message_id": messageID,
	})
	return err
}

func (a *App) sendTyping(ctx context.Context, chatID int64) {
	payload := map[string]any{
		"chat_id": chatID,
		"action":  "typing",
	}
	if topic := replyTopic(ctx); topic != 0 {
		payload["message_thread_id"] = topic
	}
	_, _ = a.tgAPI(ctx, "sendChatAction", payload)
}

func (a *App) sendMessage(ctx context.Context, chatID int64, text string, replyMarkup any) error {
	var firstErr error
	chunks := splitChunks(text, 4000)
	for i, chunk := range chunks {
		payload := map[string]any{
			"chat_id": chatID,
			"text":    chunk,
		}
		// Reply inside the topic the user wrote in; scheduled sends carry none.
		if topic := replyTopic(ctx); topic != 0 {
			payload["message_thread_id"] = topic
		}
		if replyMarkup != nil && i == len(chunks)-1 {
			payload["reply_markup"] = replyMarkup
		}
		if _, err := a.tgAPI(ctx, "sendMessage", payload); err != nil {
			log.Printf("sendMessage error: %v", err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

func splitChunks(s string, maxLen int) []string {
	runes := []rune(s)
	if len(runes) <= maxLen {
		return []string{s}
	}
	var out []string
	for len(runes) > 0 {
		n := maxLen
		if len(runes) < n {
			n = len(runes)
		}
		out = append(out, string(runes[:n]))
		runes = runes[n:]
	}
	return out
}

func (a *App) runTelegramLoop(ctx context.Context) {
	var offset int64
	for {
		if ctx.Err() != nil {
			return
		}
		data, err := a.tgAPI(ctx, "getUpdates", map[string]any{
			"offset":          offset,
			"timeout":         30,
			"allowed_updates": []string{"message", "callback_query"},
		})
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Printf("getUpdates error: %v (retrying in 5s)", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
			continue
		}
		var resp tgUpdateResponse
		if err := json.Unmarshal(data, &resp); err != nil || !resp.OK {
			continue
		}
		for _, upd := range resp.Result {
			if upd.UpdateID >= offset {
				offset = upd.UpdateID + 1
			}
			if upd.Message != nil && strings.TrimSpace(upd.Message.Text) != "" {
				a.onTelegramMessage(ctx, upd.Message)
			} else if upd.CallbackQuery != nil {
				a.onTelegramCallback(ctx, upd.CallbackQuery)
			}
		}
	}
}

func (a *App) isAllowed(chatID int64) bool {
	if len(a.cfg.AllowedChatIDs) == 0 {
		return false
	}
	return a.cfg.AllowedChatIDs[chatID]
}

// replyTopicKey carries the topic an incoming message came from.
type replyTopicKey struct{}

// withReplyTopic marks ctx so replies to this message land in its topic.
func withReplyTopic(ctx context.Context, topicID int64) context.Context {
	if topicID == 0 {
		return ctx
	}
	return context.WithValue(ctx, replyTopicKey{}, topicID)
}

// replyTopic is the topic to reply in, or zero for the main conversation.
func replyTopic(ctx context.Context) int64 {
	topic, _ := ctx.Value(replyTopicKey{}).(int64)
	return topic
}

func whoamiReply(chatID, topicID int64, bootstrap bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Chat ID: %d", chatID)
	if topicID != 0 {
		fmt.Fprintf(&b, "\nTopic ID: %d (set WATCH_TOPIC_ID=%d to stream /watch here)", topicID, topicID)
	}
	if bootstrap {
		fmt.Fprintf(&b, "\n\nAdd TELEGRAM_ALLOWED_CHAT_IDS=%d to ~/.config/remote-cli-harness/.env and restart remote-cli-harness.", chatID)
	}
	return b.String()
}

func (a *App) onTelegramMessage(ctx context.Context, msg *tgMessage) {
	ctx = withReplyTopic(ctx, msg.MessageThreadID)
	chatID := msg.Chat.ID
	text := strings.TrimSpace(msg.Text)

	if len(a.cfg.AllowedChatIDs) == 0 && text == "/whoami" {
		a.sendMessage(ctx, chatID, whoamiReply(chatID, msg.MessageThreadID, true), nil)
		return
	}
	if !a.isAllowed(chatID) {
		log.Printf("Blocked unauthorized chat_id=%d", chatID)
		return
	}
	if text == "/whoami" {
		a.sendMessage(ctx, chatID, whoamiReply(chatID, msg.MessageThreadID, false), nil)
		return
	}

	// tmux commands are fixed steps with no AI in the path. Anything else goes to Hermes.
	if reply, handled := a.remote.Handle(ctx, tmuxremote.Message{ChatID: chatID, TopicID: msg.MessageThreadID, ID: msg.MessageID, Text: text}); handled {
		if reply != "" {
			a.sendMessage(ctx, chatID, reply, nil)
		}
		return
	}

	switch {
	case text == "/help" || text == "/start":
		a.sendMessage(ctx, chatID, "คำสั่ง tmux:\n"+a.remote.Help()+
			"\n\nคำสั่งอีเมลและปฏิทิน (On-demand, MCP-only):\n"+
			"/brief - สรุปอีเมลใหม่ + Archive/ลบโปรโมชันอัตโนมัติ + ปฏิทินวันนี้\n"+
			"/logs [จำนวน|today|YYYY-MM-DD|search <คำค้น>] - ดูบันทึกวิธีคิดและการจัดการของ GLM\n"+
			"/new - เริ่มบทสนทนาใหม่\n"+
			"/reasoning <low|high|max> - ปรับระดับการคิด\n"+
			"/status - ดูสถานะและ RAM\n\n"+
			"พิมพ์คำสั่งทั่วไปเพื่อสั่งจัดการอีเมล (เช่น archive, ลบลงถังขยะ, ร่างเมล) หรือปฏิทินผ่าน MCP ได้ทันที", nil)
	case text == "/status":
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		a.reasoningMu.RLock()
		r := a.reasoning
		a.reasoningMu.RUnlock()
		a.imapStatusMu.RLock()
		imapSt := a.imapStatus
		a.imapStatusMu.RUnlock()
		logCount := 0
		if a.logger != nil {
			if entries, err := a.logger.readAll(); err == nil {
				logCount = len(entries)
			}
		}
		a.sendMessage(ctx, chatID, fmt.Sprintf(
			"remote-cli-harness status\n- Uptime: %s\n- Wrapper Heap: %.1f MB (Hermes idle = 0 MB)\n- Reasoning: %s\n- Toolsets (MCP-only): %s\n- Cron: %v\n- IMAP IDLE: %s\n- อีเมลที่แจ้งแล้ว (30 วัน): %d\n- บันทึกวิธีคิด (Decision Logs): %d รายการ (%s)",
			time.Since(a.startTime).Round(time.Second),
			float64(m.Alloc)/1024/1024,
			r,
			a.cfg.Toolsets,
			a.cfg.CronTimes,
			imapSt,
			a.store.len(),
			logCount,
			a.cfg.LogDir,
		), nil)
	case text == "/new":
		a.sessionMu.Lock()
		a.hasSession = false
		a.sessionMu.Unlock()
		a.sendMessage(ctx, chatID, "เริ่ม session ใหม่เรียบร้อยครับ", nil)
	case text == "/brief":
		go a.runBrief(ctx, chatID, "")
	case text == "/logs" || strings.HasPrefix(text, "/logs "):
		arg := strings.TrimSpace(strings.TrimPrefix(text, "/logs"))
		if a.logger == nil {
			a.sendMessage(ctx, chatID, "ยังไม่ได้ตั้งค่าระบบบันทึก log", nil)
			return
		}
		a.sendMessage(ctx, chatID, a.logger.queryLogs(arg, time.Now()), nil)
	case strings.HasPrefix(text, "/reasoning "):
		lvl := strings.TrimSpace(strings.TrimPrefix(text, "/reasoning "))
		if lvl != "low" && lvl != "high" && lvl != "max" {
			a.sendMessage(ctx, chatID, "ค่าที่รองรับคือ: low, high, max", nil)
			return
		}
		a.reasoningMu.Lock()
		a.reasoning = lvl
		a.reasoningMu.Unlock()
		a.sendMessage(ctx, chatID, "ตั้ง reasoning_effort = "+lvl+" เรียบร้อยครับ", nil)
	default:
		go a.handleAgentTurn(ctx, chatID, text, true, "")
	}
}

func (a *App) handleAgentTurn(ctx context.Context, chatID int64, prompt string, useSession bool, header string) bool {
	return a.handleAgentTurnWithKind(ctx, chatID, prompt, useSession, header, "chat")
}

// handleAgentTurnWithKind runs Hermes, extracts and logs GLM's thinking/decision
// trace, and delivers the reply to Telegram.
func (a *App) handleAgentTurnWithKind(ctx context.Context, chatID int64, prompt string, useSession bool, header string, kind string) bool {
	typingCtx, cancelTyping := context.WithCancel(ctx)
	defer cancelTyping()
	go func() {
		a.sendTyping(typingCtx, chatID)
		t := time.NewTicker(4 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-typingCtx.Done():
				return
			case <-t.C:
				a.sendTyping(typingCtx, chatID)
			}
		}
	}()

	turnStart := time.Now()
	sinceUnix := float64(turnStart.UnixNano())/1e9 - 0.5
	reply, err := a.runHermes(ctx, prompt, useSession)
	cancelTyping()

	var stateDBPath string
	if a.logger != nil {
		stateDBPath = a.logger.stateDBPath
	}
	internalReasoning, mcpCalls := extractHermesTrace(ctx, stateDBPath, sinceUnix)

	if err != nil {
		if a.logger != nil {
			_ = a.logger.record(turnStart, DecisionEntry{
				Kind:              kind,
				Prompt:            prompt,
				InternalReasoning: internalReasoning,
				MCPCalls:          mcpCalls,
				Error:             err.Error(),
			})
		}
		a.sendMessage(ctx, chatID, "เกิดข้อผิดพลาด: "+err.Error(), nil)
		return false
	}

	var thought string
	reply, thought = extractThoughtLog(reply)

	var markup any
	var approvalAction string
	if m := approvalRe.FindStringSubmatch(reply); len(m) == 2 {
		approvalAction = strings.TrimSpace(m[1])
		reply = strings.TrimSpace(approvalRe.ReplaceAllString(reply, ""))
		id := newApprovalID()
		now := time.Now()
		a.approvalsMu.Lock()
		for k, v := range a.approvals {
			if now.Sub(v.CreatedAt) > 15*time.Minute {
				delete(a.approvals, k)
			}
		}
		a.approvals[id] = &PendingApproval{
			ID:        id,
			ChatID:    chatID,
			Action:    approvalAction,
			CreatedAt: now,
		}
		a.approvalsMu.Unlock()
		reply += "\n\nคำสั่งที่รออนุมัติ:\n" + approvalAction
		markup = map[string]any{
			"inline_keyboard": [][]map[string]string{
				{
					{"text": "✅ อนุมัติ", "callback_data": "approve:" + id},
					{"text": "❌ ยกเลิก", "callback_data": "cancel:" + id},
				},
			},
		}
	}

	if reply == "" && thought != "" {
		reply = "ดำเนินการเรียบร้อยครับ (ดูรายละเอียดวิธีคิดได้ที่ /logs)"
	}

	if a.logger != nil {
		if err := a.logger.record(turnStart, DecisionEntry{
			Kind:              kind,
			Prompt:            prompt,
			ThoughtLog:        thought,
			InternalReasoning: internalReasoning,
			MCPCalls:          mcpCalls,
			ApprovalAction:    approvalAction,
			Reply:             reply,
		}); err != nil {
			log.Printf("decision log write error: %v", err)
		}
	}

	if header != "" {
		reply = header + "\n\n" + reply
	}
	return a.sendMessage(ctx, chatID, reply, markup) == nil
}

func runCheckInbox(cfg *Config, store *notifiedStore) {
	a := &App{cfg: cfg, store: store}
	emails, err := a.fetchUnread(context.Background())
	if err != nil {
		log.Fatalf("check-inbox: %v", err)
	}
	fresh := make(map[string]bool)
	for _, m := range store.filterNew(emails) {
		fresh[m.MsgID] = true
	}
	for _, m := range emails {
		state := "notified"
		if fresh[m.MsgID] {
			state = "NEW"
		}
		fmt.Printf("%-8s %s %s | %s | %s\n", state, m.MsgID, m.Date.Format("2006-01-02 15:04"), m.From, m.Subject)
	}
	fmt.Printf("unread (last %d days): %d, new: %d, store entries: %d\n", briefLookbackDays, len(emails), len(fresh), store.len())
}

func newApprovalID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

func (a *App) onTelegramCallback(ctx context.Context, cb *tgCallbackQuery) {
	if cb.Message == nil || !a.isAllowed(cb.Message.Chat.ID) {
		return
	}
	ctx = withReplyTopic(ctx, cb.Message.MessageThreadID)
	_, _ = a.tgAPI(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": cb.ID})

	actionType, id, ok := strings.Cut(cb.Data, ":")
	if !ok {
		return
	}

	a.approvalsMu.Lock()
	pending, exists := a.approvals[id]
	if exists && pending.ChatID != cb.Message.Chat.ID {
		a.approvalsMu.Unlock()
		log.Printf("Blocked cross-chat approval callback: chat_id=%d owner=%d", cb.Message.Chat.ID, pending.ChatID)
		return
	}
	delete(a.approvals, id)
	a.approvalsMu.Unlock()

	if !exists || time.Since(pending.CreatedAt) > 15*time.Minute {
		_, _ = a.tgAPI(ctx, "editMessageReplyMarkup", map[string]any{
			"chat_id":    cb.Message.Chat.ID,
			"message_id": cb.Message.MessageID,
		})
		a.sendMessage(ctx, cb.Message.Chat.ID, "คำขอนี้หมดอายุหรือถูกดำเนินการไปแล้วครับ", nil)
		return
	}

	_, _ = a.tgAPI(ctx, "editMessageReplyMarkup", map[string]any{
		"chat_id":    cb.Message.Chat.ID,
		"message_id": cb.Message.MessageID,
	})

	if actionType == "cancel" {
		a.sendMessage(ctx, cb.Message.Chat.ID, "❌ ยกเลิกคำสั่งแล้วครับ", nil)
		return
	}
	if actionType == "approve" {
		a.sendMessage(ctx, cb.Message.Chat.ID, "✅ อนุมัติแล้ว กำลังสั่ง Hermes ดำเนินการ...", nil)
		go a.handleAgentTurnWithKind(ctx, cb.Message.Chat.ID, "[APPROVED_BY_USER] "+pending.Action, true, "", "approval")
	}
}
