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
	"sync"
	"syscall"
	"time"

	"github.com/chunnylab/remote-cli-harness/internal/tmuxremote"
)

type Config struct {
	TelegramToken   string
	AllowedChatIDs  map[int64]bool
	SayPrograms     []string
	UnlockMinutes   int
	TOTPSecret      string
	WatchTopicID    int64
	STTBin          string
	STTModel        string
	STTKeywords     string
	STTCmd          string
	STTChunkSeconds int
}

type chatTopicKey struct {
	chatID  int64
	topicID int64
}

type App struct {
	cfg        *Config
	httpClient *http.Client
	apiBase    string
	startTime  time.Time
	remote     *tmuxremote.Service
	msgMu      sync.Mutex
	msgHist    map[chatTopicKey][]int64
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
		TOTPSecret:      strings.TrimSpace(os.Getenv("TOTP_SECRET")),
		WatchTopicID:    envInt64("WATCH_TOPIC_ID"),
		STTBin:          strings.TrimSpace(os.Getenv("STT_BIN")),
		STTModel:        strings.TrimSpace(os.Getenv("STT_MODEL")),
		STTKeywords:     strings.TrimSpace(os.Getenv("STT_KEYWORDS")),
		STTCmd:          strings.TrimSpace(os.Getenv("STT_CMD")),
		STTChunkSeconds: envInt("STT_CHUNK_SECONDS"),
	}
	if v := strings.TrimSpace(os.Getenv("WATCH_TOPIC_ID")); v != "" && cfg.WatchTopicID == 0 {
		log.Printf("WATCH_TOPIC_ID=%q is not a number: /attach will fall back to the current chat", v)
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

func printCLIUsage() {
	fmt.Println("Usage: remote-cli-harness [command]")
	fmt.Println("")
	fmt.Println("Commands:")
	fmt.Println("  run              Start the Telegram remote CLI daemon (default)")
	fmt.Println("  setup [--env f]  Interactive setup wizard for Telegram token, chat ID, harnesses, and MFA")
	fmt.Println("  detect-chat-id   Auto-detect a Telegram Group or DM Chat ID from the next message")
	fmt.Println("  doctor [--env f] Check config, tmux, systemd service, STT, and Telegram Topics")
	fmt.Println("  status           Show version, config path, and systemd service status")
	fmt.Println("  logs [-f] [-n N] Show systemd journal logs for the service")
	fmt.Println("  restart          Restart the systemd user service")
	fmt.Println("  update [--force] Pull latest changes, rebuild, and restart the service")
	fmt.Println("  uninstall        Stop service and remove installed binary, STT, and config")
	fmt.Println("  version          Print the installed build commit")
	fmt.Println("  help             Show this help message")
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "setup":
			if err := runSetup(ctx, os.Args[2:]); err != nil {
				log.Fatalf("setup failed: %v", err)
			}
			return
		case "detect-chat-id":
			if err := runDetectChatID(ctx, os.Args[2:]); err != nil {
				log.Fatalf("detect-chat-id failed: %v", err)
			}
			return
		case "doctor":
			if err := runDoctor(ctx, os.Args[2:]); err != nil {
				log.Fatalf("doctor failed: %v", err)
			}
			return
		case "status":
			if err := runStatus(ctx, os.Args[2:]); err != nil {
				log.Fatalf("status failed: %v", err)
			}
			return
		case "logs":
			if err := runLogs(ctx, os.Args[2:]); err != nil {
				log.Fatalf("logs failed: %v", err)
			}
			return
		case "restart":
			if err := runRestart(ctx, os.Args[2:]); err != nil {
				log.Fatalf("restart failed: %v", err)
			}
			return
		case "update":
			if err := runUpdate(ctx, os.Args[2:]); err != nil {
				log.Fatalf("update failed: %v", err)
			}
			return
		case "uninstall":
			if err := runUninstall(ctx, os.Args[2:]); err != nil {
				log.Fatalf("uninstall failed: %v", err)
			}
			return
		case "version", "-v", "--version":
			fmt.Println(currentCommit())
			return
		case "help", "-h", "--help":
			printCLIUsage()
			return
		case "run":
			// fall through to start daemon
		default:
			fmt.Fprintf(os.Stderr, "Unknown command: %s\n\n", os.Args[1])
			printCLIUsage()
			os.Exit(1)
		}
	}

	cfg := loadConfig()
	if cfg.TelegramToken == "" {
		log.Fatal("TELEGRAM_BOT_TOKEN is required (run 'remote-cli-harness setup' or set in ~/.config/remote-cli-harness/.env)")
	}

	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.IdleConnTimeout = 15 * time.Second

	app := &App{
		cfg: cfg,
		httpClient: &http.Client{
			Timeout:   45 * time.Second,
			Transport: tr,
		},
		startTime: time.Now(),
	}
	remote, err := newRemote(cfg, app)
	if err != nil {
		log.Fatal(err)
	}
	app.remote = remote

	if err := app.registerBotCommands(ctx); err != nil {
		log.Printf("setMyCommands warning: %v", err)
	}

	log.Printf("remote-cli-harness started (allowed_chats=%d, say_programs=%v, fallback_topic=%d)",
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
	UpdateID      int64            `json:"update_id"`
	Message       *tgMessage       `json:"message"`
	CallbackQuery *tgCallbackQuery `json:"callback_query"`
}

type tgMessage struct {
	MessageID       int64        `json:"message_id"`
	MessageThreadID int64        `json:"message_thread_id"`
	Chat            tgChat       `json:"chat"`
	Text            string       `json:"text"`
	Voice           *tgAudioFile `json:"voice"`
	Audio           *tgAudioFile `json:"audio"`
}

type tgCallbackQuery struct {
	ID      string     `json:"id"`
	Message *tgMessage `json:"message"`
	Data    string     `json:"data"`
}

type tgChat struct {
	ID      int64  `json:"id"`
	Type    string `json:"type"`
	IsForum bool   `json:"is_forum"`
}

type tgBotCommand struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}

func botCommands() []tgBotCommand {
	return []tgBotCommand{
		{Command: "sessions", Description: "List tmux sessions and attach with one tap"},
		{Command: "attach", Description: "Attach live view to a tmux session"},
		{Command: "close", Description: "Close stream and delete the session topic"},
		{Command: "active", Description: "Show all currently attached sessions"},
		{Command: "peek", Description: "Capture recent lines without attaching"},
		{Command: "send", Description: "Send one line of input to a session"},
		{Command: "unlock", Description: "Unlock shell input with a 6-digit TOTP code"},
		{Command: "lock", Description: "Re-lock shell input immediately"},
		{Command: "status", Description: "Show uptime, memory, and harnesses"},
		{Command: "whoami", Description: "Show current Chat ID and Topic ID"},
		{Command: "clear", Description: "Delete recent messages in this chat or topic"},
		{Command: "help", Description: "Show commands and quick actions"},
	}
}

func (a *App) registerBotCommands(ctx context.Context) error {
	_, err := a.tgAPI(ctx, "setMyCommands", map[string]any{
		"commands": botCommands(),
	})
	return err
}

func inlineKeyboardMarkup(buttons [][]tmuxremote.Button) map[string]any {
	if len(buttons) == 0 {
		return nil
	}
	rows := make([][]map[string]string, 0, len(buttons))
	for _, row := range buttons {
		if len(row) == 0 {
			continue
		}
		tgRow := make([]map[string]string, 0, len(row))
		for _, btn := range row {
			tgRow = append(tgRow, map[string]string{
				"text":          btn.Text,
				"callback_data": btn.Data,
			})
		}
		rows = append(rows, tgRow)
	}
	if len(rows) == 0 {
		return nil
	}
	return map[string]any{"inline_keyboard": rows}
}

func (a *App) tgAPI(ctx context.Context, method string, payload any) ([]byte, error) {
	base := a.apiBase
	if base == "" {
		base = "https://api.telegram.org"
	}
	endpoint := fmt.Sprintf("%s/bot%s/%s", strings.TrimRight(base, "/"), a.cfg.TelegramToken, method)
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

// Send, Edit, Delete, CreateTopic, and DeleteTopic satisfy tmuxremote.Telegram.
func (a *App) Send(ctx context.Context, chatID, threadID int64, text string, buttons [][]tmuxremote.Button) (int64, error) {
	payload := map[string]any{
		"chat_id":              chatID,
		"text":                 text,
		"parse_mode":           "HTML",
		"link_preview_options": map[string]any{"is_disabled": true},
	}
	if threadID != 0 {
		payload["message_thread_id"] = threadID
	}
	if markup := inlineKeyboardMarkup(buttons); markup != nil {
		payload["reply_markup"] = markup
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
	a.trackMessage(chatID, threadID, resp.Result.MessageID)
	return resp.Result.MessageID, nil
}

func (a *App) Edit(ctx context.Context, chatID, messageID int64, text string, buttons [][]tmuxremote.Button) error {
	payload := map[string]any{
		"chat_id":              chatID,
		"message_id":           messageID,
		"text":                 text,
		"parse_mode":           "HTML",
		"link_preview_options": map[string]any{"is_disabled": true},
	}
	if markup := inlineKeyboardMarkup(buttons); markup != nil {
		payload["reply_markup"] = markup
	}
	_, err := a.tgAPI(ctx, "editMessageText", payload)
	return err
}

func (a *App) trackMessage(chatID, topicID, msgID int64) {
	if msgID == 0 {
		return
	}
	const maxTracked = 200
	key := chatTopicKey{chatID: chatID, topicID: topicID}
	a.msgMu.Lock()
	defer a.msgMu.Unlock()
	if a.msgHist == nil {
		a.msgHist = make(map[chatTopicKey][]int64)
	}
	ids := a.msgHist[key]
	if len(ids) > 0 && ids[len(ids)-1] == msgID {
		return
	}
	ids = append(ids, msgID)
	if len(ids) > maxTracked {
		ids = ids[len(ids)-maxTracked:]
	}
	a.msgHist[key] = ids
}

func (a *App) clearChat(ctx context.Context, chatID, topicID int64) {
	key := chatTopicKey{chatID: chatID, topicID: topicID}
	a.msgMu.Lock()
	ids := a.msgHist[key]
	delete(a.msgHist, key)
	a.msgMu.Unlock()
	if len(ids) == 0 {
		return
	}
	// Telegram deleteMessages accepts up to 100 message IDs per call.
	for i := 0; i < len(ids); i += 100 {
		end := min(i+100, len(ids))
		chunk := ids[i:end]
		if _, err := a.tgAPI(ctx, "deleteMessages", map[string]any{
			"chat_id":     chatID,
			"message_ids": chunk,
		}); err != nil {
			for _, id := range chunk {
				_ = a.Delete(ctx, chatID, id)
			}
		}
	}
}

func (a *App) Delete(ctx context.Context, chatID, messageID int64) error {
	_, err := a.tgAPI(ctx, "deleteMessage", map[string]any{
		"chat_id":    chatID,
		"message_id": messageID,
	})
	return err
}

func (a *App) CreateTopic(ctx context.Context, chatID int64, name string) (int64, error) {
	var data []byte
	var err error
	for attempt := range 3 {
		data, err = a.tgAPI(ctx, "createForumTopic", map[string]any{
			"chat_id": chatID,
			"name":    name,
		})
		if err == nil {
			break
		}
		// Do not retry 4xx API errors (for example missing Manage Topics permission).
		if strings.Contains(err.Error(), "HTTP 4") || ctx.Err() != nil || attempt == 2 {
			return 0, err
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	var resp struct {
		Result struct {
			MessageThreadID int64 `json:"message_thread_id"`
		} `json:"result"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return 0, err
	}
	return resp.Result.MessageThreadID, nil
}

func (a *App) EditTopic(ctx context.Context, chatID, topicID int64, name string) error {
	_, err := a.tgAPI(ctx, "editForumTopic", map[string]any{
		"chat_id":           chatID,
		"message_thread_id": topicID,
		"name":              name,
	})
	return err
}

func (a *App) DeleteTopic(ctx context.Context, chatID, topicID int64) error {
	_, err := a.tgAPI(ctx, "deleteForumTopic", map[string]any{
		"chat_id":           chatID,
		"message_thread_id": topicID,
	})
	return err
}

func (a *App) answerCallback(ctx context.Context, callbackID, text string) {
	if callbackID == "" {
		return
	}
	payload := map[string]any{"callback_query_id": callbackID}
	if text != "" {
		if r := []rune(text); len(r) > 180 {
			text = string(r[:180])
		}
		payload["text"] = text
	}
	if _, err := a.tgAPI(ctx, "answerCallbackQuery", payload); err != nil {
		log.Printf("answerCallbackQuery error: %v", err)
	}
}

func (a *App) sendReply(ctx context.Context, chatID int64, reply tmuxremote.Reply) error {
	if reply.Text == "" {
		return nil
	}
	if _, err := a.Send(ctx, chatID, replyTopic(ctx), reply.Text, reply.Buttons); err != nil {
		log.Printf("sendMessage error: %v", err)
		return err
	}
	return nil
}

func (a *App) runTelegramLoop(ctx context.Context) {
	var offset int64
	voiceSem := make(chan struct{}, 2)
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
			log.Printf("getUpdates invalid response (retrying in 5s): err=%v ok=%v", err, resp.OK)
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
			continue
		}
		for _, upd := range resp.Result {
			if upd.UpdateID >= offset {
				offset = upd.UpdateID + 1
			}
			switch {
			case upd.CallbackQuery != nil:
				a.onCallbackQuery(ctx, upd.CallbackQuery)
			case upd.Message != nil && strings.TrimSpace(upd.Message.Text) != "":
				a.onTelegramMessage(ctx, upd.Message)
			case upd.Message != nil && (upd.Message.Voice != nil || upd.Message.Audio != nil):
				msg := upd.Message
				select {
				case voiceSem <- struct{}{}:
					go func() {
						defer func() { <-voiceSem }()
						a.onVoiceMessage(ctx, msg)
					}()
				default:
					_, _ = a.Send(ctx, msg.Chat.ID, msg.MessageThreadID, "Busy transcribing another voice message. Please try again in a moment.", nil)
				}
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

func whoamiReply(chatID, topicID int64, bootstrap, isForum bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Chat ID: %d", chatID)
	if topicID != 0 {
		fmt.Fprintf(&b, "\nTopic ID: %d (optional fallback: WATCH_TOPIC_ID=%d)", topicID, topicID)
	}
	if !isForum {
		b.WriteString("\n\nWarning: Topics is not enabled in this chat. Enable Topics (Group -> ... -> Manage Group -> Topics) before using sessions, then re-check /whoami because the group ID changes to -100...")
	}
	if bootstrap {
		fmt.Fprintf(&b, "\n\nAdd TELEGRAM_ALLOWED_CHAT_IDS=%d to ~/.config/remote-cli-harness/.env and restart remote-cli-harness.", chatID)
	}
	return b.String()
}

func topicsRequiredReply(chat tgChat) tmuxremote.Reply {
	reason := "This group does not have Topics enabled."
	if chat.Type == "private" {
		reason = "Direct messages are not supported."
	}
	return tmuxremote.Reply{
		Text: "<b>Topics Required (Must Have)</b>\n" +
			reason + " <code>remote-cli-harness</code> requires a Telegram group with <b>Topics</b> enabled so each tmux session gets its own thread.\n\n" +
			"How to enable:\n" +
			"1. Open your Telegram group -> tap <code>...</code> -> <b>Manage Group</b> -> enable <b>Topics</b>.\n" +
			"2. Enabling Topics changes the group ID to <code>-100...</code>. Send <code>/whoami</code> in the group, update <code>TELEGRAM_ALLOWED_CHAT_IDS</code> in <code>.env</code> if needed, and restart.",
	}
}

func stripBotMention(text string) string {
	cmd, rest, hasRest := strings.Cut(strings.TrimSpace(text), " ")
	if strings.HasPrefix(cmd, "/") {
		if base, _, ok := strings.Cut(cmd, "@"); ok {
			cmd = base
		}
	}
	if hasRest {
		return cmd + " " + rest
	}
	return cmd
}

func (a *App) statusReply(ctx context.Context) tmuxremote.Reply {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	totpState := "disabled"
	if a.cfg.TOTPSecret != "" {
		totpState = "enabled"
	}
	return tmuxremote.Reply{
		Text: fmt.Sprintf(
			"<b>remote-cli-harness status</b>\n- Version: %s\n- Uptime: %s\n- Heap: %.1f MB\n- Active attached streams: %d\n- Allowed harnesses (SAY_PROGRAMS): %s\n- TOTP MFA (/unlock): %s\n- Voice STT: %s\n- Fallback topic (WATCH_TOPIC_ID): %d",
			tmuxremote.Escape(a.versionStatusLine(ctx)),
			time.Since(a.startTime).Round(time.Second),
			float64(m.Alloc)/1024/1024,
			a.remote.ActiveCount(),
			tmuxremote.Escape(strings.Join(a.cfg.SayPrograms, ", ")),
			totpState,
			tmuxremote.Escape(a.sttStatus()),
			a.cfg.WatchTopicID,
		),
		Buttons: [][]tmuxremote.Button{
			{
				{Text: "Sessions", Data: "cmd:sessions"},
				{Text: "Active Streams", Data: "cmd:active"},
			},
		},
	}
}

func (a *App) welcomeCard() tmuxremote.Reply {
	return tmuxremote.Reply{
		Text: "<b>remote-cli-harness</b>\nControl local tmux sessions directly from Telegram.\n\n" +
			a.remote.Help() +
			"\n\n<b>Bot commands</b>\n" +
			"<code>/status</code> - Show uptime, memory, active streams, and harnesses\n" +
			"<code>/whoami</code> - Show current Chat ID and Topic ID\n" +
			"<code>/clear</code> - Delete recent messages in this chat or topic (use <code>//clear</code> for tmux)\n" +
			"<code>/help</code> - Show this command card",
		Buttons: [][]tmuxremote.Button{
			{
				{Text: "Sessions", Data: "cmd:sessions"},
				{Text: "Active Streams", Data: "cmd:active"},
			},
			{
				{Text: "Status", Data: "cmd:status"},
				{Text: "Help", Data: "cmd:help"},
			},
		},
	}
}

func (a *App) onCallbackQuery(ctx context.Context, cq *tgCallbackQuery) {
	if cq.Message == nil {
		a.answerCallback(ctx, cq.ID, "")
		return
	}
	chatID := cq.Message.Chat.ID
	if !a.isAllowed(chatID) {
		log.Printf("Blocked unauthorized callback chat_id=%d", chatID)
		a.answerCallback(ctx, cq.ID, "Unauthorized")
		return
	}
	ctx = withReplyTopic(ctx, cq.Message.MessageThreadID)
	if !cq.Message.Chat.IsForum {
		log.Printf("Rejected non-forum callback chat_id=%d type=%s", chatID, cq.Message.Chat.Type)
		a.answerCallback(ctx, cq.ID, "Topics required")
		_ = a.sendReply(ctx, chatID, topicsRequiredReply(cq.Message.Chat))
		return
	}

	if cq.Data == "cmd:status" {
		a.answerCallback(ctx, cq.ID, "Status")
		_ = a.sendReply(ctx, chatID, a.statusReply(ctx))
		return
	}

	reply, toast, handled := a.remote.HandleCallback(ctx, tmuxremote.Callback{
		ChatID:    chatID,
		TopicID:   cq.Message.MessageThreadID,
		MessageID: cq.Message.MessageID,
		Data:      cq.Data,
	})
	if handled {
		a.answerCallback(ctx, cq.ID, toast)
		if reply.Text != "" {
			_ = a.sendReply(ctx, chatID, reply)
		}
		return
	}
	a.answerCallback(ctx, cq.ID, "")
}

func (a *App) onTelegramMessage(ctx context.Context, msg *tgMessage) {
	ctx = withReplyTopic(ctx, msg.MessageThreadID)
	chatID := msg.Chat.ID
	text := strings.TrimSpace(msg.Text)
	norm := stripBotMention(text)

	if len(a.cfg.AllowedChatIDs) == 0 && norm == "/whoami" {
		_ = a.sendReply(ctx, chatID, tmuxremote.Reply{Text: whoamiReply(chatID, msg.MessageThreadID, true, msg.Chat.IsForum)})
		return
	}
	if !a.isAllowed(chatID) {
		log.Printf("Blocked unauthorized chat_id=%d", chatID)
		return
	}
	a.trackMessage(chatID, msg.MessageThreadID, msg.MessageID)
	if norm == "/whoami" {
		_ = a.sendReply(ctx, chatID, tmuxremote.Reply{Text: whoamiReply(chatID, msg.MessageThreadID, false, msg.Chat.IsForum)})
		return
	}
	if !msg.Chat.IsForum {
		log.Printf("Rejected non-forum chat_id=%d type=%s", chatID, msg.Chat.Type)
		_ = a.sendReply(ctx, chatID, topicsRequiredReply(msg.Chat))
		return
	}
	if norm == "/clear" {
		a.clearChat(ctx, chatID, msg.MessageThreadID)
		return
	}

	if reply, handled := a.remote.Handle(ctx, tmuxremote.Message{
		ChatID:  chatID,
		TopicID: msg.MessageThreadID,
		ID:      msg.MessageID,
		Text:    text,
	}); handled {
		if reply.Text != "" {
			_ = a.sendReply(ctx, chatID, reply)
		}
		return
	}

	switch norm {
	case "/help", "/start":
		_ = a.sendReply(ctx, chatID, a.welcomeCard())
	case "/status":
		_ = a.sendReply(ctx, chatID, a.statusReply(ctx))
	default:
		_ = a.sendReply(ctx, chatID, tmuxremote.Reply{
			Text: "Unknown command. Tap Sessions to pick a tmux session, or use /help for all commands.",
			Buttons: [][]tmuxremote.Button{
				{
					{Text: "Sessions", Data: "cmd:sessions"},
					{Text: "Help", Data: "cmd:help"},
				},
			},
		})
	}
}
