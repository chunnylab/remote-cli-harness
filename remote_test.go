package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	tmuxremote "github.com/chunnylab/tmux-remote"
)

// The tmux stream talks to Telegram through the app.
var _ tmuxremote.Telegram = (*App)(nil)

// refusingTelegram fails every call: nothing in these tests may reach Telegram.
type refusingTelegram struct{}

func (refusingTelegram) Send(context.Context, int64, int64, string) (int64, error) {
	return 0, errors.New("test must not send to Telegram")
}

func (refusingTelegram) Edit(context.Context, int64, int64, string) error {
	return errors.New("test must not edit on Telegram")
}

func (refusingTelegram) Delete(context.Context, int64, int64) error {
	return errors.New("test must not delete on Telegram")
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

	// Anything that is not a tmux command falls through to the Hermes turn.
	for _, text := range []string{"archive เมลโปรโมชัน", "/brief", "/reasoning high"} {
		if reply, handled := remote.Handle(ctx, tmuxremote.Message{ChatID: 1, Text: text}); handled || reply != "" {
			t.Fatalf("%q: must fall through to Hermes, got %q %v", text, reply, handled)
		}
	}
	if len(ran) != 0 {
		t.Fatalf("text meant for Hermes ran tmux: %v", ran)
	}
	reply, handled := remote.Handle(ctx, tmuxremote.Message{ChatID: 1, Text: "/say nope hi"})
	if !handled || !strings.Contains(reply, "can't find session") {
		t.Fatalf("/say: got %q %v", reply, handled)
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
	if err := json.Unmarshal([]byte(`{"message_id":1,"chat":{"id":5},"text":"/say a440 hi","message_thread_id":20978}`), &msg); err != nil || msg.MessageThreadID != 20978 {
		t.Fatalf("thread of an incoming message: %d %v", msg.MessageThreadID, err)
	}
	if got := replyTopic(withReplyTopic(context.Background(), 20978)); got != 20978 {
		t.Fatalf("reply must go to the topic the message came from, got %d", got)
	}
	// A message outside any topic, or a scheduled send, must not name a topic.
	if got := replyTopic(withReplyTopic(context.Background(), 0)); got != 0 {
		t.Fatalf("got %d", got)
	}
}
