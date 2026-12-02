package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chunnylab/remote-cli-harness/internal/tmuxremote"
)

// The tmux stream talks to Telegram through the app.
var _ tmuxremote.Telegram = (*App)(nil)

// refusingTelegram fails every call: nothing in these tests may reach Telegram.
type refusingTelegram struct{}

func (refusingTelegram) Send(context.Context, int64, int64, string, [][]tmuxremote.Button) (int64, error) {
	return 0, errors.New("test must not send to Telegram")
}

func (refusingTelegram) Edit(context.Context, int64, int64, string, [][]tmuxremote.Button) error {
	return errors.New("test must not edit on Telegram")
}

func (refusingTelegram) Delete(context.Context, int64, int64) error {
	return errors.New("test must not delete on Telegram")
}

func (refusingTelegram) CreateTopic(context.Context, int64, string) (int64, error) {
	return 0, errors.New("test must not create topic on Telegram")
}

func (refusingTelegram) EditTopic(context.Context, int64, int64, string) error {
	return errors.New("test must not edit topic on Telegram")
}

func (refusingTelegram) DeleteTopic(context.Context, int64, int64) error {
	return errors.New("test must not delete topic on Telegram")
}

func TestRemoteRouting(t *testing.T) {
	remote, err := newRemote(&Config{SayPrograms: []string{"claude"}}, refusingTelegram{})
	if err != nil {
		t.Fatal(err)
	}
	var ran [][]string
	remote.Tmux = func(_ context.Context, argv ...string) (string, error) {
		ran = append(ran, argv)
		return "", errors.New("tmux error: can't find session: nope")
	}
	ctx := context.Background()

	for _, text := range []string{"hello", "/status", "/help"} {
		if reply, handled := remote.Handle(ctx, tmuxremote.Message{ChatID: 1, Text: text}); handled || reply.Text != "" {
			t.Fatalf("%q: must not be handled by tmuxremote, got %q %v", text, reply.Text, handled)
		}
	}
	if len(ran) != 0 {
		t.Fatalf("non-tmux message ran tmux: %v", ran)
	}
	reply, handled := remote.Handle(ctx, tmuxremote.Message{ChatID: 1, Text: "/send nope hi"})
	if !handled || !strings.Contains(reply.Text, "can't find session") {
		t.Fatalf("/send: got %q %v", reply.Text, handled)
	}
}

func TestParseList(t *testing.T) {
	if got := parseList("  ", "claude"); len(got) != 1 || got[0] != "claude" {
		t.Fatalf("empty setting must mean the default, got %v", got)
	}
	if got := parseList(" claude, agy ,", "claude"); len(got) != 2 || got[0] != "claude" || got[1] != "agy" {
		t.Fatalf("got %v", got)
	}
}

func TestRepliesFollowTheTopicOfTheMessage(t *testing.T) {
	var msg tgMessage
	if err := json.Unmarshal([]byte(`{"message_id":1,"chat":{"id":5},"text":"/send dev hi","message_thread_id":20978}`), &msg); err != nil || msg.MessageThreadID != 20978 {
		t.Fatalf("thread of an incoming message: %d %v", msg.MessageThreadID, err)
	}
	if got := replyTopic(withReplyTopic(context.Background(), 20978)); got != 20978 {
		t.Fatalf("reply must go to the topic the message came from, got %d", got)
	}
	if got := replyTopic(withReplyTopic(context.Background(), 0)); got != 0 {
		t.Fatalf("got %d", got)
	}
}

func TestWhoamiReply(t *testing.T) {
	got := whoamiReply(12345, 0, true)
	if !strings.Contains(got, "Chat ID: 12345") || !strings.Contains(got, "TELEGRAM_ALLOWED_CHAT_IDS=12345") || strings.Contains(got, "Topic ID") {
		t.Fatalf("unexpected bootstrap reply: %q", got)
	}
	gotTopic := whoamiReply(12345, 999, false)
	if !strings.Contains(gotTopic, "Chat ID: 12345") || !strings.Contains(gotTopic, "WATCH_TOPIC_ID=999") {
		t.Fatalf("unexpected topic reply: %q", gotTopic)
	}
}

func TestStripBotMention(t *testing.T) {
	if got := stripBotMention("/sessions@my_bot"); got != "/sessions" {
		t.Fatalf("got %q", got)
	}
	if got := stripBotMention("/attach@my_bot dev"); got != "/attach dev" {
		t.Fatalf("got %q", got)
	}
	if got := stripBotMention("hello@world"); got != "hello@world" {
		t.Fatalf("non-command must stay intact, got %q", got)
	}
}

func TestBotCommandsAndInlineMarkup(t *testing.T) {
	cmds := botCommands()
	if len(cmds) < 8 {
		t.Fatalf("expected standard tmux commands, got %d", len(cmds))
	}
	markup := inlineKeyboardMarkup([][]tmuxremote.Button{{{Text: "Sessions", Data: "cmd:sessions"}}})
	if markup == nil {
		t.Fatal("expected inline keyboard markup")
	}
	if inlineKeyboardMarkup(nil) != nil {
		t.Fatal("empty buttons must produce nil markup")
	}
}

func TestClearCommandDeletesTrackedMessages(t *testing.T) {
	var deletedIDs []int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":200}}`))
		case strings.HasSuffix(r.URL.Path, "/deleteMessages"):
			var req struct {
				MessageIDs []int64 `json:"message_ids"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			deletedIDs = append(deletedIDs, req.MessageIDs...)
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := &Config{
		TelegramToken:  "123:TEST",
		AllowedChatIDs: map[int64]bool{-1001: true},
		SayPrograms:    []string{"claude"},
	}
	app := &App{
		cfg:        cfg,
		httpClient: srv.Client(),
		apiBase:    srv.URL,
	}
	remote, err := newRemote(cfg, app)
	if err != nil {
		t.Fatal(err)
	}
	app.remote = remote

	ctx := context.Background()
	app.onTelegramMessage(ctx, &tgMessage{
		MessageID: 100,
		Chat:      struct{ ID int64 `json:"id"` }{ID: -1001},
		Text:      "/whoami",
	})
	app.onTelegramMessage(ctx, &tgMessage{
		MessageID:       300,
		MessageThreadID: 55,
		Chat:            struct{ ID int64 `json:"id"` }{ID: -1001},
		Text:            "other topic",
	})
	app.onTelegramMessage(ctx, &tgMessage{
		MessageID: 101,
		Chat:      struct{ ID int64 `json:"id"` }{ID: -1001},
		Text:      "/clear",
	})

	if len(deletedIDs) != 3 || deletedIDs[0] != 100 || deletedIDs[1] != 200 || deletedIDs[2] != 101 {
		t.Fatalf("expected deleted IDs [100 200 101], got %v", deletedIDs)
	}
}
