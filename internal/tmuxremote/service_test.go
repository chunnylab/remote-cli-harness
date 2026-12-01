package tmuxremote

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
)

// refusingTelegram fails every call: nothing in these tests may reach Telegram.
type refusingTelegram struct{}

func (refusingTelegram) Send(context.Context, int64, int64, string, [][]Button) (int64, error) {
	return 0, errors.New("test must not send to Telegram")
}

func (refusingTelegram) Edit(context.Context, int64, int64, string, [][]Button) error {
	return errors.New("test must not edit on Telegram")
}

func (refusingTelegram) Delete(context.Context, int64, int64) error {
	return errors.New("test must not delete on Telegram")
}

func (refusingTelegram) CreateTopic(context.Context, int64, string) (int64, error) {
	return 0, errors.New("test must not create topic on Telegram")
}

func (refusingTelegram) DeleteTopic(context.Context, int64, int64) error {
	return errors.New("test must not delete topic on Telegram")
}

func TestNewValidatesConfig(t *testing.T) {
	s, err := New(Config{}, refusingTelegram{})
	if err != nil {
		t.Fatal(err)
	}
	if !s.agents["claude"] || len(s.agents) != 1 || s.cfg.UnlockMinutes != 10 || len(s.unlock.secret) != 0 {
		t.Fatalf("defaults: agents=%v minutes=%d", s.agents, s.cfg.UnlockMinutes)
	}
	if s.Tmux == nil {
		t.Fatal("Tmux must default to the real tmux runner")
	}
	for name, cfg := range map[string]Config{
		"minutes too many":  {UnlockMinutes: 121},
		"minutes negative":  {UnlockMinutes: -1},
		"secret not base32": {TOTPSecret: "not base32!!"},
		"secret too short":  {TOTPSecret: "GEZDGNBV"},
		"topic negative":    {StreamTopicID: -1},
	} {
		if _, err := New(cfg, refusingTelegram{}); err == nil {
			t.Fatalf("%s: want error", name)
		}
	}
}

func TestHandleClaimsOnlyItsOwnCommands(t *testing.T) {
	var ran [][]string
	s, err := New(Config{AgentPrograms: []string{"agy", "claude"}, TOTPSecret: "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"}, refusingTelegram{})
	if err != nil {
		t.Fatal(err)
	}
	s.Tmux = func(_ context.Context, argv ...string) (string, error) {
		ran = append(ran, argv)
		return "", errors.New("tmux error: can't find session: x")
	}
	ctx := context.Background()

	// Text that is not a command of this package must fall through to the host.
	for _, text := range []string{"archive promo emails", "/brief", "/status", "/logs", "/detachx", "/sendx a440 hi"} {
		if reply, handled := s.Handle(ctx, Message{ChatID: 1, Text: text}); handled || reply.Text != "" {
			t.Fatalf("%q: must not be claimed, got %q %v", text, reply.Text, handled)
		}
	}
	if len(ran) != 0 {
		t.Fatalf("unclaimed text ran tmux: %v", ran)
	}

	for _, text := range []string{"/sessions", "/ls", "/peek", "/peek x", "/attach", "/attach x", "/detach", "/close", "/active", "/send", "/send x hi", "/unlock", "/unlock 123456", "/lock"} {
		reply, handled := s.Handle(ctx, Message{ChatID: 1, Text: text})
		if !handled || reply.Text == "" {
			t.Fatalf("%q: must be claimed with a reply, got %q %v", text, reply.Text, handled)
		}
	}
	if !strings.Contains(s.Help(), "agy, claude") || !strings.Contains(s.Help(), "/attach <session>") {
		t.Fatalf("help: %q", s.Help())
	}
}

func TestSessionsCardListsAttachButtons(t *testing.T) {
	s, err := New(Config{}, refusingTelegram{})
	if err != nil {
		t.Fatal(err)
	}
	s.Tmux = func(_ context.Context, argv ...string) (string, error) {
		return "api\tclaude\t/srv/api\nweb\tagy\t/srv/web\n", nil
	}
	reply, handled := s.Handle(context.Background(), Message{ChatID: 1, Text: "/sessions"})
	if !handled || !strings.Contains(reply.Text, "api | claude") || len(reply.Buttons) < 2 {
		t.Fatalf("unexpected sessions card: %+v", reply)
	}
	if reply.Buttons[0][0].Data != "attach:api" || reply.Buttons[0][1].Data != "attach:web" {
		t.Fatalf("unexpected attach buttons: %+v", reply.Buttons)
	}
}

// topicTelegram simulates Telegram topics, messages, and deletions in memory.
type topicTelegram struct {
	mu            sync.Mutex
	nextMsgID     int64
	nextTopicID   int64
	allowTopics   bool
	deleted       []int64
	deletedTopics []int64
	createdTopics map[int64]string
	edits         chan string
}

func (tg *topicTelegram) Send(_ context.Context, _, _ int64, _ string, _ [][]Button) (int64, error) {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	tg.nextMsgID++
	return 100 + tg.nextMsgID, nil
}

func (tg *topicTelegram) Edit(_ context.Context, _, _ int64, text string, _ [][]Button) error {
	if tg.edits != nil {
		tg.edits <- text
	}
	return nil
}

func (tg *topicTelegram) Delete(_ context.Context, _, id int64) error {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	tg.deleted = append(tg.deleted, id)
	return nil
}

func (tg *topicTelegram) CreateTopic(_ context.Context, _ int64, name string) (int64, error) {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	if !tg.allowTopics {
		return 0, errors.New("topics not enabled")
	}
	tg.nextTopicID++
	id := 500 + tg.nextTopicID
	if tg.createdTopics == nil {
		tg.createdTopics = map[int64]string{}
	}
	tg.createdTopics[id] = name
	return id, nil
}

func (tg *topicTelegram) DeleteTopic(_ context.Context, _, topicID int64) error {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	tg.deletedTopics = append(tg.deletedTopics, topicID)
	return nil
}

func (tg *topicTelegram) deletedSoFar() string {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	return fmt.Sprint(tg.deleted)
}

func TestAttachedTopicTypesDirectlyAndClearsOnDetachAndClose(t *testing.T) {
	base, _ := fakeTmux("claude")
	var mu sync.Mutex
	var calls [][]string
	tg := &topicTelegram{allowTopics: true, edits: make(chan string, 64)}
	s := &Service{
		agents: map[string]bool{"claude": true},
		cfg:    Config{UnlockMinutes: 10},
		Tmux: func(ctx context.Context, argv ...string) (string, error) {
			mu.Lock()
			calls = append(calls, argv)
			mu.Unlock()
			if argv[0] == "capture-pane" {
				return "ready", nil
			}
			return base(ctx, argv...)
		},
		unlock:  &unlockState{},
		watcher: &watcher{},
		bound:   map[int64]string{},
		tg:      tg,
	}
	typedSince := func() (out []string) {
		mu.Lock()
		defer mu.Unlock()
		for _, c := range calls {
			if c[0] == "send-keys" && c[3] == "-l" {
				out = append(out, c[len(c)-1])
			}
		}
		calls = nil
		return out
	}

	ctx := context.Background()
	t.Cleanup(func() {
		for _, e := range s.watcher.stopAll(false) {
			waitDone(e)
		}
	})
	in := func(topic, id int64, text string) (Reply, bool) {
		return s.Handle(ctx, Message{ChatID: 1, TopicID: topic, ID: id, Text: text})
	}

	// Attaching two sessions from the main chat creates two dedicated topics concurrently.
	r1, ok := in(0, 10, "/attach api")
	if !ok || !strings.Contains(r1.Text, "Attached to api") {
		t.Fatalf("/attach api: got %+v %v", r1, ok)
	}
	r2, ok := in(0, 11, "/attach web")
	if !ok || !strings.Contains(r2.Text, "Attached to web") {
		t.Fatalf("/attach web: got %+v %v", r2, ok)
	}
	if s.ActiveCount() != 2 {
		t.Fatalf("want 2 concurrent attached sessions, got %d", s.ActiveCount())
	}

	// Topic 501 belongs to api; topic 502 belongs to web.
	// Plain text, //slash commands, and session-less /send route directly without naming the session.
	for _, tc := range []struct {
		topic, id  int64
		text, want string
	}{
		{501, 20, "run tests", "run tests"},
		{501, 21, "//compact", "/compact"},
		{502, 22, "/send retry", "retry"},
		{502, 23, "/send other build prod", "build prod"},
	} {
		typedSince()
		if reply, handled := in(tc.topic, tc.id, tc.text); !handled || reply.Text != "" {
			t.Fatalf("%q: got %+v %v", tc.text, reply, handled)
		}
		if got := typedSince(); len(got) != 1 || got[0] != tc.want {
			t.Fatalf("%q: typed %q, want %q", tc.text, got, tc.want)
		}
	}

	// /detach on topic 501 clears its stream message and unbinds topic 501 while keeping 502 live.
	dr, ok := in(501, 23, "/detach")
	if !ok || !strings.Contains(dr.Text, "Detached from api") {
		t.Fatalf("/detach: got %+v %v", dr, ok)
	}
	if s.ActiveCount() != 1 {
		t.Fatalf("topic 502 must remain active after detaching 501, got %d", s.ActiveCount())
	}
	// After detach, plain text in topic 501 must fall through (no longer bound).
	if reply, handled := in(501, 24, "hello"); handled || reply.Text != "" {
		t.Fatalf("after /detach plain text must not be sent to tmux, got %+v %v", reply, handled)
	}

	// /close on topic 502 detaches, clears the screen, and deletes the forum topic.
	cr, ok := in(502, 25, "/close")
	if !ok || cr.Text != "" {
		t.Fatalf("/close inside deleted topic must return empty reply, got %+v %v", cr, ok)
	}
	if s.ActiveCount() != 0 {
		t.Fatalf("want 0 active streams after /close, got %d", s.ActiveCount())
	}
	tg.mu.Lock()
	deletedTopics := fmt.Sprint(tg.deletedTopics)
	tg.mu.Unlock()
	if deletedTopics != "[502]" {
		t.Fatalf("expected topic 502 to be deleted, got %s", deletedTopics)
	}
}
