package tmuxremote

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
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

func (refusingTelegram) EditTopic(context.Context, int64, int64, string) error {
	return errors.New("test must not edit topic on Telegram")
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

	for _, text := range []string{"/sessions", "/ls", "/peek", "/peek x", "/attach", "/attach x", "/close", "/active", "/send", "/send x hi", "/unlock", "/unlock 123456", "/lock"} {
		reply, handled := s.Handle(ctx, Message{ChatID: 1, Text: text})
		if !handled || reply.Text == "" {
			t.Fatalf("%q: must be claimed with a reply, got %q %v", text, reply.Text, handled)
		}
	}
	if !strings.Contains(s.Help(), "agy, claude") || !strings.Contains(s.Help(), "<code>/attach &lt;session&gt;</code> - ") {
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
	if !handled || !strings.Contains(reply.Text, "<code>api</code> | claude") || len(reply.Buttons) < 2 {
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
	editedTopics  map[int64]string
	edits         chan string
	sent          []string
	topicErr      error
}

func (tg *topicTelegram) Send(_ context.Context, _, _ int64, text string, _ [][]Button) (int64, error) {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	tg.sent = append(tg.sent, text)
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

func (tg *topicTelegram) EditTopic(_ context.Context, _, topicID int64, name string) error {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	if tg.editedTopics == nil {
		tg.editedTopics = map[int64]string{}
	}
	tg.editedTopics[topicID] = name
	return nil
}

func (tg *topicTelegram) DeleteTopic(_ context.Context, _, topicID int64) error {
	tg.mu.Lock()
	defer tg.mu.Unlock()
	tg.deletedTopics = append(tg.deletedTopics, topicID)
	return tg.topicErr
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

	// /close on topic 501 clears its stream message, deletes topic 501, and keeps 502 live.
	dr, ok := in(501, 23, "/close")
	if !ok || dr.Text != "" {
		t.Fatalf("/close inside deleted topic must return empty reply, got %+v %v", dr, ok)
	}
	if s.ActiveCount() != 1 {
		t.Fatalf("topic 502 must remain active after closing 501, got %d", s.ActiveCount())
	}
	// After /close, plain text in topic 501 must fall through (no longer bound).
	if reply, handled := in(501, 24, "hello"); handled || reply.Text != "" {
		t.Fatalf("after /close plain text must not be sent to tmux, got %+v %v", reply, handled)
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
	if deletedTopics != "[501 502]" {
		t.Fatalf("expected topics 501 and 502 to be deleted, got %s", deletedTopics)
	}
}

func TestCloseDeletesStaleTopicWithoutActiveStream(t *testing.T) {
	tg := &topicTelegram{allowTopics: true, edits: make(chan string, 16)}
	s, err := New(Config{}, tg)
	if err != nil {
		t.Fatal(err)
	}

	// /close inside a stale topic (no active stream in memory, e.g. after daemon restart)
	r, handled := s.Handle(context.Background(), Message{ChatID: 100, TopicID: 601, ID: 1, Text: "/close"})
	if !handled || r.Text != "" {
		t.Fatalf("/close inside stale topic must return empty reply, got %+v %v", r, handled)
	}

	// close:<topicID> callback from a stale stream card must also delete the topic.
	cr, alert, handled := s.HandleCallback(context.Background(), Callback{ChatID: 100, TopicID: 602, Data: "close:602"})
	if !handled || alert != "Closed" || cr.Text != "" {
		t.Fatalf("close callback on stale topic: got (%+v, %q, %v)", cr, alert, handled)
	}

	tg.mu.Lock()
	deleted := fmt.Sprint(tg.deletedTopics)
	tg.mu.Unlock()
	if deleted != "[601 602]" {
		t.Fatalf("expected stale topics [601 602] to be deleted, got %s", deleted)
	}
}

// Telegram rejects a whole message whose HTML is malformed, so whatever tmux or
// Telegram says, every text of this package has to stay well formed.
func TestEveryTextIsWellFormedHTML(t *testing.T) {
	const nasty = "tmux error: can't find <s> & \"x\" ```\n"
	tg := &topicTelegram{allowTopics: true, edits: make(chan string, 64), topicErr: errors.New(nasty)}
	s, err := New(Config{}, tg)
	if err != nil {
		t.Fatal(err)
	}
	s.Tmux = func(_ context.Context, argv ...string) (string, error) {
		switch argv[0] {
		case "has-session":
			return "", nil
		case "list-panes":
			return "api\tpr<og>\t/srv/a&b\n", nil
		case "display":
			return "pr<og>\n", nil
		case "capture-pane":
			return "<b>not bold</b> & ```", nil
		}
		return "", errors.New(nasty)
	}
	ctx := context.Background()
	t.Cleanup(func() {
		for _, e := range s.watcher.stopAll(false) {
			waitDone(e)
		}
	})

	var texts []string
	keep := func(text string) { texts = append(texts, text) }
	for _, m := range []Message{
		{Text: "/sessions"},
		{Text: "/peek api"},
		{Text: "/peek nope"},
		{Text: "/attach api"},
		{TopicID: 501, Text: "/close"}, // DeleteTopic fails
		{Text: "/attach api"},
		{Text: "/close all"},   // DeleteTopic fails
		{Text: "/send api hi"}, // refused: pane program is not a harness
		{Text: "/send nope hi"},
		{Text: "/active"},
	} {
		reply, handled := s.Handle(ctx, Message{ChatID: 1, TopicID: m.TopicID, Text: m.Text})
		if !handled {
			t.Fatalf("%s: not handled", m.Text)
		}
		keep(reply.Text)
	}
	for _, data := range []string{"attach:nope", "key:api:C-c", "close:999"} {
		reply, toast, _ := s.HandleCallback(ctx, Callback{ChatID: 1, Data: data})
		keep(reply.Text)
		keep(toast)
	}
	keep(s.Help())
	for _, e := range s.watcher.stopAll(false) {
		waitDone(e)
	}
	for drained := false; !drained; {
		select {
		case edited := <-tg.edits:
			keep(edited)
		default:
			drained = true
		}
	}
	tg.mu.Lock()
	texts = append(texts, tg.sent...)
	tg.mu.Unlock()

	for _, text := range texts {
		if err := wellFormed(text); err != nil {
			t.Errorf("Telegram would reject %q: %v", text, err)
		}
	}
}

// wellFormed reports whether Telegram can parse text as HTML.
func wellFormed(text string) error {
	if text == "" {
		return nil
	}
	d := xml.NewDecoder(strings.NewReader("<x>" + text + "</x>"))
	for {
		if _, err := d.Token(); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
	}
}

func TestAttachValidatesBeforeCreatingTabAndRenamesExistingTab(t *testing.T) {
	tg := &topicTelegram{allowTopics: true, edits: make(chan string, 64)}
	s := &Service{
		agents: map[string]bool{"claude": true},
		cfg:    Config{UnlockMinutes: 10, StreamTopicID: 20978},
		Tmux: func(_ context.Context, argv ...string) (string, error) {
			if argv[0] == "has-session" && argv[2] != "=api" && argv[2] != "=web" {
				return "", fmt.Errorf("tmux error: can't find session: %s", strings.TrimPrefix(argv[2], "="))
			}
			if argv[0] == "capture-pane" {
				return "ready", nil
			}
			return "api\tclaude\t/srv/api\nweb\tclaude\t/srv/web\n", nil
		},
		unlock:  &unlockState{},
		watcher: &watcher{},
		bound:   map[int64]string{},
		tg:      tg,
	}
	t.Cleanup(func() {
		for _, e := range s.watcher.stopAll(false) {
			waitDone(e)
		}
	})
	ctx := context.Background()

	// 1. /sessions in the main control topic (20978) replies inline without creating any tab.
	rSess, ok := s.Handle(ctx, Message{ChatID: 1, TopicID: 20978, Text: "/sessions"})
	if !ok || !strings.Contains(rSess.Text, "api") || len(tg.createdTopics) != 0 {
		t.Fatalf("/sessions must not create a topic: reply=%+v created=%v", rSess, tg.createdTopics)
	}

	// 2. /attach with a non-existent or malformed session fails before creating any tab.
	for _, bad := range []string{"/attach nope", "/attach bad.name"} {
		rBad, handled := s.Handle(ctx, Message{ChatID: 1, TopicID: 20978, Text: bad})
		if !handled || rBad.Text == "" || len(rBad.Buttons) == 0 {
			t.Fatalf("%q: expected error reply with Sessions button, got %+v", bad, rBad)
		}
	}
	if len(tg.createdTopics) != 0 || len(tg.editedTopics) != 0 {
		t.Fatalf("failed /attach must not create or rename any topic: created=%v edited=%v", tg.createdTopics, tg.editedTopics)
	}

	// 3. Valid /attach from the main control topic (20978) creates a new tab named after the tmux session.
	rOK, handled := s.Handle(ctx, Message{ChatID: 1, TopicID: 20978, Text: "/attach api"})
	if !handled || !strings.Contains(rOK.Text, `tab "api"`) {
		t.Fatalf("/attach api from main topic: got %+v %v", rOK, handled)
	}
	if tg.createdTopics[501] != "api" {
		t.Fatalf("expected created topic 501 named 'api', got %v", tg.createdTopics)
	}

	// 4. Valid /attach inside a separate existing tab (900) attaches there and renames the tab to the tmux session name.
	rTab, handled := s.Handle(ctx, Message{ChatID: 1, TopicID: 900, Text: "/attach web"})
	if !handled || rTab.Text != "" {
		t.Fatalf("/attach web inside existing tab: got %+v %v", rTab, handled)
	}
	if tg.editedTopics[900] != "web" {
		t.Fatalf("expected existing topic 900 renamed to 'web', got %v", tg.editedTopics)
	}
}
