package tmuxremote

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func fastWatch(t *testing.T) {
	t.Helper()
	oldEvery, oldGiveUp, oldSecond, oldBeat := watchEvery, watchGiveUp, watchSecond, watchHeartbeat
	t.Cleanup(func() {
		watchEvery, watchGiveUp, watchSecond, watchHeartbeat = oldEvery, oldGiveUp, oldSecond, oldBeat
	})
	watchEvery, watchGiveUp, watchSecond, watchHeartbeat = 2*time.Millisecond, 40*time.Millisecond, time.Millisecond, 20*time.Millisecond
}

// listTelegram records every send, edit, and delete in place of the Telegram API.
type listTelegram struct{ ops *[]string }

func (tg listTelegram) Send(_ context.Context, _, threadID int64, text string, _ [][]Button) (int64, error) {
	*tg.ops = append(*tg.ops, fmt.Sprintf("send %d %s", threadID, text))
	return 7, nil
}

func (tg listTelegram) Edit(_ context.Context, _, id int64, text string, _ [][]Button) error {
	*tg.ops = append(*tg.ops, fmt.Sprintf("edit %d %s", id, text))
	return nil
}

func (tg listTelegram) Delete(_ context.Context, _, id int64) error {
	*tg.ops = append(*tg.ops, fmt.Sprintf("delete %d", id))
	return nil
}

func (listTelegram) CreateTopic(context.Context, int64, string) (int64, error) {
	return 0, errors.New("no topics")
}

func (listTelegram) EditTopic(context.Context, int64, int64, string) error { return nil }

func (listTelegram) DeleteTopic(context.Context, int64, int64) error { return nil }

// rateLimitedTelegram answers the first `left` edits with Telegram's 429 body.
type rateLimitedTelegram struct {
	listTelegram
	left int
}

func (tg *rateLimitedTelegram) Edit(ctx context.Context, _, id int64, text string, buttons [][]Button) error {
	if tg.left > 0 {
		tg.left--
		return errors.New(`telegram editMessageText HTTP 429: {"ok":false,"parameters":{"retry_after":3}}`)
	}
	return tg.listTelegram.Edit(ctx, 0, id, text, buttons)
}

func TestWatchRunsUntilStopped(t *testing.T) {
	fastWatch(t)
	screens := []string{"A", "A", "B", "C"}
	var ops []string
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &Service{
		cfg:     Config{StreamTopicID: 20978},
		tg:      &rateLimitedTelegram{listTelegram{&ops}, 1},
		watcher: &watcher{},
		bound:   map[int64]string{},
		Tmux: func(_ context.Context, argv ...string) (string, error) {
			if argv[0] != "capture-pane" || argv[4] != "a440" {
				t.Errorf("unexpected tmux call %v", argv)
			}
			screen := screens[0]
			if len(screens) > 1 {
				screens = screens[1:]
			} else {
				cancel()
			}
			return screen, nil
		},
	}

	s.runWatch(ctx, &streamEntry{chatID: 1, topicID: 20978, session: "a440"})

	live, stopped := fmt.Sprintf(watchLiveHeader, "a440"), fmt.Sprintf(watchStoppedHeader, "a440")
	want := []string{"send 20978 " + live + "<pre>A</pre>", "edit 7 " + live + "<pre>B</pre>", "edit 7 " + live + "<pre>C</pre>", "edit 7 " + stopped + "<pre>C</pre>"}
	if strings.Join(ops, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(ops, "\n"), strings.Join(want, "\n"))
	}
}

func TestWatchEditsOnContentNotAnimation(t *testing.T) {
	fastWatch(t)
	spin, blink := "\n✽ Gesticulating… (22s · ↓ 1.6k tokens)", "● Bash(ls)"
	if a, b := quiet(spin+"\n"+blink), quiet("\n✻ Reticulating… (23s · ↓ 1.7k tokens · thought for 3s)\n  Bash(ls)"); a != b {
		t.Fatalf("animation must not count as a change:\n%q\n%q", a, b)
	}
	if quiet("out 1"+spin) == quiet("out 2"+spin) {
		t.Fatal("new output must count as a change")
	}

	spin2, blink2 := "\n✻ Reticulating… (23s · ↓ 1.7k tokens)", "  Bash(ls)"
	start := "start" + spin + "\n" + blink
	anim := "start" + spin2 + "\n" + blink2
	next := "next" + spin2 + "\n" + blink
	var sent, moved atomic.Bool
	ops := make(chan string, 16)
	s := &Service{
		tg:      chanTelegram{ops},
		watcher: &watcher{},
		bound:   map[int64]string{},
		Tmux: func(_ context.Context, argv ...string) (string, error) {
			switch {
			case moved.Load():
				return next, nil
			case sent.Load():
				return anim, nil
			}
			return start, nil
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); s.runWatch(ctx, &streamEntry{chatID: 1, topicID: 0, session: "a440"}) }()

	live, stopped := fmt.Sprintf(watchLiveHeader, "a440"), fmt.Sprintf(watchStoppedHeader, "a440")
	nextOp := func(want string) {
		t.Helper()
		select {
		case got := <-ops:
			if got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("watch did not produce %q", want)
		}
	}
	nextOp("send 0 " + live + "<pre>" + start + "</pre>")
	sent.Store(true)
	nextOp("edit 7 " + live + "<pre>" + anim + "</pre>")
	moved.Store(true)
	nextOp("edit 7 " + live + "<pre>" + next + "</pre>")
	cancel()
	<-done
	nextOp("edit 7 " + stopped + "<pre>" + next + "</pre>")
}

// chanTelegram reports every send, edit, and delete on a channel.
type chanTelegram struct{ ops chan<- string }

func (tg chanTelegram) Send(_ context.Context, _, threadID int64, text string, _ [][]Button) (int64, error) {
	tg.ops <- "send " + fmt.Sprint(threadID) + " " + text
	return 7, nil
}

func (tg chanTelegram) Edit(_ context.Context, _, id int64, text string, _ [][]Button) error {
	tg.ops <- "edit " + fmt.Sprint(id) + " " + text
	return nil
}

func (tg chanTelegram) Delete(_ context.Context, _, id int64) error {
	tg.ops <- "delete " + fmt.Sprint(id)
	return nil
}

func (chanTelegram) CreateTopic(context.Context, int64, string) (int64, error) {
	return 0, errors.New("no topics")
}

func (chanTelegram) EditTopic(context.Context, int64, int64, string) error { return nil }

func (chanTelegram) DeleteTopic(context.Context, int64, int64) error { return nil }

func TestPace(t *testing.T) {
	for _, tc := range []struct{ interval, since, want time.Duration }{
		{2 * time.Second, 0, 3 * time.Second},
		{10 * time.Second, 0, 10 * time.Second},
		{5 * time.Second, 5 * time.Minute, 5 * time.Second},
		{10 * time.Second, 31 * time.Minute, 6666666666},
		{2 * time.Second, 31 * time.Minute, 2 * time.Second},
	} {
		if got := pace(tc.interval, tc.since); got-tc.want > time.Millisecond || tc.want-got > time.Millisecond {
			t.Fatalf("pace(%s, %s) = %s, want %s", tc.interval, tc.since, got, tc.want)
		}
	}
}

func TestWatchGivesUpOnlyAfterFailuresLast(t *testing.T) {
	fastWatch(t)
	var ops []string
	fails := 0
	s := &Service{
		tg:      &rateLimitedTelegram{listTelegram{&ops}, 0},
		watcher: &watcher{},
		bound:   map[int64]string{},
		Tmux: func(_ context.Context, argv ...string) (string, error) {
			if argv[4] == "a440" && fails > 0 {
				fails++
				return "", errors.New("tmux error: can't find session: a440")
			}
			fails = 1
			return "A", nil
		},
	}

	s.runWatch(context.Background(), &streamEntry{chatID: 1, topicID: 0, session: "a440"})

	if len(ops) != 2 || !strings.HasPrefix(ops[1], "edit 7 "+fmt.Sprintf(watchStoppedHeader, "a440")) {
		t.Fatalf("a dead session must still end with a detached message, got %q", ops)
	}
	if fails <= 6 {
		t.Fatalf("a short outage must not end the watch, it stopped after %d failed ticks", fails)
	}
}

func TestWatchDetachDeletesLiveMessage(t *testing.T) {
	fastWatch(t)
	n := 0
	ops := make(chan string, 64)
	s := &Service{
		tg:      chanTelegram{ops},
		watcher: &watcher{},
		bound:   map[int64]string{},
		Tmux: func(_ context.Context, argv ...string) (string, error) {
			n++
			return fmt.Sprint(n), nil
		},
	}
	if err := s.watcher.start(context.Background(), 1, 0, "a440", false, func(ctx context.Context, entry *streamEntry) {
		s.runWatch(ctx, entry)
	}); err != nil {
		t.Fatal(err)
	}

	deadline := time.After(2 * time.Second)
	for i := 0; i < 3; i++ {
		select {
		case <-ops:
		case <-deadline:
			t.Fatal("watch did not send/edit the message")
		}
	}

	entry, ok := s.watcher.stopTopic(0, true)
	if !ok {
		t.Fatal("expected active stream on topic 0")
	}
	<-entry.done

	foundDelete := false
	for !foundDelete {
		select {
		case op := <-ops:
			if op == "delete 7" {
				foundDelete = true
			}
		case <-time.After(time.Second):
			t.Fatal("detach must delete the live screen message")
		}
	}
}

func TestAttachRejectsBadSession(t *testing.T) {
	s := &Service{
		watcher: &watcher{},
		bound:   map[int64]string{},
		Tmux: func(_ context.Context, argv ...string) (string, error) {
			return "", fmt.Errorf("tmux error: can't find session: a4")
		},
	}
	if _, err := s.attach(context.Background(), 1, 0, "a440.x"); err == nil || !strings.Contains(err.Error(), "/attach &lt;session&gt;") {
		t.Fatalf("malformed name: got %v", err)
	}
	if _, err := s.attach(context.Background(), 1, 0, "a4"); err == nil || !strings.Contains(err.Error(), "can't find session") {
		t.Fatalf("missing session: got %v", err)
	}
}
