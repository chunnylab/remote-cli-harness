package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/chunnylab/remote-cli-harness/internal/tmuxremote"
)

type Config struct {
	TelegramToken  string
	AllowedChatIDs map[int64]bool
	SayPrograms    []string
	UnlockMinutes  int
	TOTPSecret     string
	WatchTopicID   int64
}

type App struct {
	cfg        *Config
	httpClient *http.Client
	startTime  time.Time
	remote     *tmuxremote.Service
}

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
		TelegramToken:  strings.TrimSpace(os.Getenv("TELEGRAM_BOT_TOKEN")),
		AllowedChatIDs: make(map[int64]bool),
		SayPrograms:    parseList(os.Getenv("SAY_PROGRAMS"), "claude"),
		UnlockMinutes:  envInt("UNLOCK_MINUTES"),
		TOTPSecret:     strings.TrimSpace(os.Getenv("TOTP_SECRET")),
		WatchTopicID:   envInt64("WATCH_TOPIC_ID"),
	}
	if v := strings.TrimSpace(os.Getenv("WATCH_TOPIC_ID")); v != "" && cfg.WatchTopicID == 0 {
		log.Printf("WATCH_TOPIC_ID=%q is not a number: /watch will show in the main conversation", v)
	}
	if v := strings.TrimSpace(os.Getenv("TELEGRAM_ALLOWED_CHAT_IDS")); v != "" {
		for _, part := range strings.Split(v, ",") {
			part = strings.TrimSpace(part)
			if id, err := strconv.ParseInt(part, 10, 64); err == nil {
				cfg.AllowedChatIDs[id] = true
			}
		}
	}
	return cfg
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

// parseList reads a comma-separated setting. Empty means the fallback default.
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

func newRemote(cfg *Config, host tmuxremote.Telegram) (*tmuxremote.Service, error) {
	return tmuxremote.New(tmuxremote.Config{
		AgentPrograms: cfg.SayPrograms,
		UnlockMinutes: cfg.UnlockMinutes,
		TOTPSecret:    cfg.TOTPSecret,
		StreamTopicID: cfg.WatchTopicID,
	}, host)
}

func main() {
	cfg := loadConfig()
	if cfg.TelegramToken == "" {
		log.Fatal("TELEGRAM_BOT_TOKEN is required (set in ~/.config/remote-cli-harness/.env)")
	}

	app := &App{
		cfg:        cfg,
		httpClient: &http.Client{Timeout: 45 * time.Second},
		startTime:  time.Now(),
	}
	remote, err := newRemote(cfg, app)
	if err != nil {
		log.Fatal(err)
	}
	app.remote = remote

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.Printf("remote-cli-harness started (allowed_chats=%d, say_programs=%v, watch_topic=%d)",
		len(cfg.AllowedChatIDs), cfg.SayPrograms, cfg.WatchTopicID)

	app.runTelegramLoop(ctx)
	log.Println("remote-cli-harness stopped cleanly")
}

// --- Telegram Bot Long-Polling ---

type tgUpdateResponse struct {
	OK     bool       `json:"ok"`
	Result []tgUpdate `json:"result"`
}

type tgUpdate struct {
	UpdateID int64      `json:"update_id"`
	Message  *tgMessage `json:"message"`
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
		// Strip the request URL carrying the bot token before logging.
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

// Send, Edit, and Delete satisfy tmuxremote.Telegram for live /watch streaming.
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

func (a *App) sendMessage(ctx context.Context, chatID int64, text string) error {
	var firstErr error
	for _, chunk := range splitChunks(text, 4000) {
		payload := map[string]any{
			"chat_id": chatID,
			"text":    chunk,
		}
		if topic := replyTopic(ctx); topic != 0 {
			payload["message_thread_id"] = topic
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
			"allowed_updates": []string{"message"},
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

type replyTopicKey struct{}

func withReplyTopic(ctx context.Context, topicID int64) context.Context {
	if topicID == 0 {
		return ctx
	}
	return context.WithValue(ctx, replyTopicKey{}, topicID)
}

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
		_ = a.sendMessage(ctx, chatID, whoamiReply(chatID, msg.MessageThreadID, true))
		return
	}
	if !a.isAllowed(chatID) {
		log.Printf("Blocked unauthorized chat_id=%d", chatID)
		return
	}
	if text == "/whoami" {
		_ = a.sendMessage(ctx, chatID, whoamiReply(chatID, msg.MessageThreadID, false))
		return
	}

	if reply, handled := a.remote.Handle(ctx, tmuxremote.Message{
		ChatID:  chatID,
		TopicID: msg.MessageThreadID,
		ID:      msg.MessageID,
		Text:    text,
	}); handled {
		if reply != "" {
			_ = a.sendMessage(ctx, chatID, reply)
		}
		return
	}

	switch text {
	case "/help", "/start":
		_ = a.sendMessage(ctx, chatID, a.remote.Help()+
			"\n\nBot commands:\n"+
			"/whoami - Show current Chat ID and Topic ID\n"+
			"/status - Show uptime, memory usage, and configured harnesses\n"+
			"/help - Show this help message")
	case "/status":
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		totpState := "disabled"
		if a.cfg.TOTPSecret != "" {
			totpState = "enabled"
		}
		_ = a.sendMessage(ctx, chatID, fmt.Sprintf(
			"remote-cli-harness status\n- Uptime: %s\n- Heap: %.1f MB\n- Allowed harnesses (SAY_PROGRAMS): %s\n- TOTP MFA (/unlock): %s\n- Watch topic: %d",
			time.Since(a.startTime).Round(time.Second),
			float64(m.Alloc)/1024/1024,
			strings.Join(a.cfg.SayPrograms, ", "),
			totpState,
			a.cfg.WatchTopicID,
		))
	default:
		_ = a.sendMessage(ctx, chatID, "Unknown command. Send /ls to list tmux sessions, /watch <session> to follow a session, or /help for all commands.")
	}
}
