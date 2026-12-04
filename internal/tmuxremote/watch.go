package tmuxremote

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	watchLiveHeader    = "<b>▶ Attached: %s</b>\nType directly here to send input to this tmux session (use // for slash commands).\n\n"
	watchStoppedHeader = "<b>⏹ Detached: %s</b>\n\n"
)

// Telegram has no streaming for bots: an attached view edits one message in place.
// The API documents no edit rate, and the limit is not steady: on 2026-12-01 one
// edit every two seconds hit 429 after 291 s, 291 s and 501 s in three runs,
// with waits of 21 s to 101 s, and did not hit it in two runs of 9 and 22
// minutes. Each stream therefore edits only when the content of the pane moved,
// scales its base interval with the number of concurrent streams, waits out each
// 429, and edits more slowly after one.
var (
	watchEvery           = 2 * time.Second
	watchSlowest         = 10 * time.Second // edit interval after repeated 429s
	watchCalm            = 30 * time.Minute // without a 429, after which the interval eases back
	watchHeartbeat       = 30 * time.Second // refresh of a screen whose only changes are animation
	watchGiveUp          = 5 * time.Minute  // of failed ticks in a row, tmux or Telegram
	watchSecond          = time.Second      // the unit of retry_after
	maxConcurrentStreams = 5
)

// Telegram answers 429 with the number of seconds to wait inside the body.
var retryAfterRe = regexp.MustCompile(`"retry_after":(\d+)`)

// Claude Code redraws its status line (spinner, elapsed time, token count)
// several times a second and blinks a marker in front of the running tool.
// quiet removes both, so two captures that differ only in animation compare
// equal.
var (
	statusLineRe = regexp.MustCompile(`(?m)^[^\pL\pN\s]{1,3} \pL[^\n]*… \([^\n]*\ds[^\n]*\)$`)
	blinkRe      = regexp.MustCompile(`(?m)^[ ●\t]+`)
)

func quiet(screen string) string {
	return blinkRe.ReplaceAllString(statusLineRe.ReplaceAllString(screen, "…"), "")
}

// pace is the edit interval for the next tick. sinceLimit is zero right after
// Telegram asked for a wait, and the time since the last such request otherwise.
// ponytail: the limit is not documented, so this guesses at it; measure and
// set a fixed interval if Telegram publishes one.
func pace(interval time.Duration, sinceLimit time.Duration) time.Duration {
	switch {
	case sinceLimit == 0:
		return min(interval*3/2, watchSlowest)
	case sinceLimit > watchCalm && interval > watchEvery:
		return max(interval*2/3, watchEvery)
	}
	return interval
}

// call runs one Telegram request, waiting out the 429 it names. It returns how
// many of those waits it took. Other errors and a third 429 go to the caller.
func (s *Service) call(ctx context.Context, do func() error) (waits int, err error) {
	for tries := 0; ; tries++ {
		err := do()
		n, ok := retryAfter(err)
		if err == nil || !ok || tries == 2 {
			return tries, err
		}
		wait := time.Duration(n+1) * watchSecond
		log.Printf("/attach: Telegram asks to wait %s", wait)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return tries, ctx.Err()
		case <-timer.C:
		}
	}
}

func retryAfter(err error) (int, bool) {
	if err == nil {
		return 0, false
	}
	if m := retryAfterRe.FindStringSubmatch(err.Error()); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil {
			return n, true
		}
	}
	return 0, false
}

type streamEntry struct {
	chatID       int64
	topicID      int64
	session      string
	cancel       context.CancelFunc
	done         chan struct{}
	owner        any
	clearOnStop  atomic.Bool
	createdTopic bool
}

// watcher manages concurrent attached streams keyed by Telegram topic ID
// (topic 0 represents the main chat).
type watcher struct {
	mu      sync.Mutex
	streams map[int64]*streamEntry
}

func (w *watcher) ensureMap() {
	if w.streams == nil {
		w.streams = map[int64]*streamEntry{}
	}
}

func (w *watcher) count() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.streams)
}

func (w *watcher) findBySession(session string) (*streamEntry, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, e := range w.streams {
		if e.session == session {
			return e, true
		}
	}
	return nil, false
}

func (w *watcher) list() []streamSnapshot {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]streamSnapshot, 0, len(w.streams))
	for _, e := range w.streams {
		out = append(out, streamSnapshot{TopicID: e.topicID, Session: e.session, CreatedTopic: e.createdTopic})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Session != out[j].Session {
			return out[i].Session < out[j].Session
		}
		return out[i].TopicID < out[j].TopicID
	})
	return out
}

type streamSnapshot struct {
	TopicID      int64
	Session      string
	CreatedTopic bool
}

func (w *watcher) start(parent context.Context, chatID, topic int64, session string, createdTopic bool, run func(ctx context.Context, entry *streamEntry)) error {
	ctx, cancel := context.WithCancel(parent)
	w.mu.Lock()
	w.ensureMap()
	old := w.streams[topic]
	if old == nil && len(w.streams) >= maxConcurrentStreams {
		w.mu.Unlock()
		cancel()
		return fmt.Errorf("Maximum of %d concurrent attached sessions reached. Close one first with /close or /active.", maxConcurrentStreams)
	}
	entry := &streamEntry{
		chatID:       chatID,
		topicID:      topic,
		session:      session,
		cancel:       cancel,
		done:         make(chan struct{}),
		owner:        new(int),
		createdTopic: createdTopic,
	}
	w.streams[topic] = entry
	w.mu.Unlock()

	if old != nil {
		old.clearOnStop.Store(true)
		old.cancel()
	}

	go func() {
		defer close(entry.done)
		defer cancel()
		run(ctx, entry)
		w.mu.Lock()
		defer w.mu.Unlock()
		if cur, ok := w.streams[topic]; ok && cur.owner == entry.owner {
			delete(w.streams, topic)
		}
	}()
	return nil
}

// onAir reports whether an attached stream is currently live in topic.
func (w *watcher) onAir(topic int64) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, ok := w.streams[topic]
	return ok
}

func (w *watcher) isOwner(topic int64, owner any) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	cur, ok := w.streams[topic]
	return ok && cur.owner == owner
}

func (w *watcher) stopTopic(topic int64, clearMessage bool) (*streamEntry, bool) {
	w.mu.Lock()
	entry, ok := w.streams[topic]
	if ok {
		delete(w.streams, topic)
	}
	w.mu.Unlock()
	if !ok {
		return nil, false
	}
	if clearMessage {
		entry.clearOnStop.Store(true)
	}
	entry.cancel()
	return entry, true
}

func (w *watcher) stopAll(clearMessage bool) []*streamEntry {
	w.mu.Lock()
	entries := make([]*streamEntry, 0, len(w.streams))
	for topic, e := range w.streams {
		entries = append(entries, e)
		delete(w.streams, topic)
	}
	w.mu.Unlock()
	for _, e := range entries {
		if clearMessage {
			e.clearOnStop.Store(true)
		}
		e.cancel()
	}
	return entries
}

func liveButtons(session string, topicID int64) [][]Button {
	if len(session) > 52 {
		return [][]Button{
			{{Text: "Close & Clear", Data: fmt.Sprintf("close:%d", topicID)}},
		}
	}
	return [][]Button{
		{
			{Text: "Enter", Data: "key:" + session + ":Enter"},
			{Text: "Tab", Data: "key:" + session + ":Tab"},
			{Text: "Esc", Data: "key:" + session + ":Escape"},
			{Text: "Ctrl+C", Data: "key:" + session + ":C-c"},
		},
		{
			{Text: "↑", Data: "key:" + session + ":Up"},
			{Text: "↓", Data: "key:" + session + ":Down"},
			{Text: "←", Data: "key:" + session + ":Left"},
			{Text: "→", Data: "key:" + session + ":Right"},
		},
		{
			{Text: "Close & Clear", Data: fmt.Sprintf("close:%d", topicID)},
		},
	}
}

func stoppedButtons(session string) [][]Button {
	if len(session) > 52 {
		return [][]Button{
			{{Text: "Sessions", Data: "cmd:sessions"}},
		}
	}
	return [][]Button{
		{
			{Text: "Re-attach " + session, Data: "attach:" + session},
			{Text: "Sessions", Data: "cmd:sessions"},
		},
	}
}

// attach validates that the requested tmux session exists before creating or
// renaming any Telegram topic, then streams the pane into one message edited in
// place. When called from the main chat or configured main control topic, it
// creates a dedicated topic named after the tmux session so multiple sessions
// run side by side.
func (s *Service) attach(ctx context.Context, chatID, threadID int64, arg string) (Reply, error) {
	name := strings.TrimSpace(arg)
	if !tmuxSessionRe.MatchString(name) {
		return Reply{}, errors.New("Usage: <code>/attach &lt;session&gt;</code>")
	}
	// Validate the exact tmux session before creating or modifying any topic.
	if _, err := s.Tmux(ctx, "has-session", "-t", "="+name); err != nil {
		return Reply{}, err
	}

	if existing, ok := s.watcher.findBySession(name); ok && existing.topicID != 0 && existing.topicID != threadID {
		return Reply{
			Text: fmt.Sprintf("Session %s is already attached in tab %q (topic %d).", name, name, existing.topicID),
			Buttons: [][]Button{
				{
					{Text: "Close " + name, Data: fmt.Sprintf("close:%d", existing.topicID)},
					{Text: "Active Streams", Data: "cmd:active"},
				},
			},
		}, nil
	}

	targetTopic := threadID
	createdTopic := false
	isMainTab := threadID == 0 || (s.cfg.StreamTopicID != 0 && threadID == s.cfg.StreamTopicID)

	if isMainTab {
		if newTopic, err := s.tg.CreateTopic(ctx, chatID, name); err == nil && newTopic > 0 {
			targetTopic = newTopic
			createdTopic = true
		} else {
			log.Printf("/attach createForumTopic session=%s error: %v (attaching in current chat)", name, err)
		}
	} else if threadID != 0 {
		// Ensure the existing tab title matches the exact tmux session name.
		if err := s.tg.EditTopic(ctx, chatID, threadID, name); err != nil {
			log.Printf("/attach editForumTopic session=%s topic=%d error: %v", name, threadID, err)
		}
	}

	s.bind(targetTopic, name)
	log.Printf("/attach session=%s topic=%d created_topic=%v", name, targetTopic, createdTopic)
	if err := s.watcher.start(ctx, chatID, targetTopic, name, createdTopic, func(streamCtx context.Context, entry *streamEntry) {
		s.runWatch(streamCtx, entry)
	}); err != nil {
		s.unbind(targetTopic)
		if createdTopic {
			_ = s.tg.DeleteTopic(ctx, chatID, targetTopic)
		}
		return Reply{}, err
	}

	if targetTopic != threadID {
		return Reply{
			Text: fmt.Sprintf("Attached to %s in tab %q. Open that tab to view live output and type directly.", name, name),
			Buttons: [][]Button{
				{
					{Text: "Active Streams", Data: "cmd:active"},
					{Text: "Close " + name, Data: fmt.Sprintf("close:%d", targetTopic)},
				},
			},
		}, nil
	}
	return Reply{}, nil
}

func waitDone(e *streamEntry) {
	select {
	case <-e.done:
	case <-time.After(2 * time.Second):
	}
}

// detach stops an attached stream cleanly, deletes its live screen message,
// and unbinds the topic without killing the underlying tmux session.
func (s *Service) detach(ctx context.Context, chatID, threadID int64, arg string, deleteTopic bool) Reply {
	arg = strings.TrimSpace(arg)
	if arg == "all" {
		entries := s.watcher.stopAll(true)
		if len(entries) == 0 {
			return Reply{
				Text:    "No active attached sessions.",
				Buttons: [][]Button{{{Text: "Sessions", Data: "cmd:sessions"}}},
			}
		}
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			waitDone(e)
			s.unbind(e.topicID)
			names = append(names, e.session)
			if deleteTopic && e.topicID != 0 {
				_ = s.tg.DeleteTopic(ctx, chatID, e.topicID)
			}
		}
		sort.Strings(names)
		return Reply{
			Text:    fmt.Sprintf("Detached from all sessions: %s. (tmux sessions are still running.)", strings.Join(names, ", ")),
			Buttons: [][]Button{{{Text: "Sessions", Data: "cmd:sessions"}}},
		}
	}

	var entry *streamEntry
	var ok bool
	if arg != "" {
		if existing, found := s.watcher.findBySession(arg); found {
			entry, ok = s.watcher.stopTopic(existing.topicID, true)
		}
	} else {
		entry, ok = s.watcher.stopTopic(threadID, true)
		if !ok && threadID == 0 && s.cfg.StreamTopicID != 0 {
			entry, ok = s.watcher.stopTopic(s.cfg.StreamTopicID, true)
		}
	}

	if !ok {
		// Still clear any lingering binding on this topic.
		s.unbind(threadID)
		if deleteTopic && arg == "" && threadID != 0 {
			return s.deleteStaleTopic(ctx, chatID, threadID, threadID)
		}
		return Reply{
			Text:    "No active stream to close here.",
			Buttons: [][]Button{{{Text: "Sessions", Data: "cmd:sessions"}, {Text: "Active Streams", Data: "cmd:active"}}},
		}
	}

	waitDone(entry)
	s.unbind(entry.topicID)
	return s.finishClose(ctx, chatID, threadID, entry.topicID, entry.session, deleteTopic)
}

func (s *Service) deleteStaleTopic(ctx context.Context, chatID, fromTopic, targetTopic int64) Reply {
	if err := s.tg.DeleteTopic(ctx, chatID, targetTopic); err != nil {
		log.Printf("/close delete stale topic=%d error: %v", targetTopic, err)
		return Reply{
			Text:    fmt.Sprintf("Could not delete topic: %s", Escape(err.Error())),
			Buttons: [][]Button{{{Text: "Sessions", Data: "cmd:sessions"}}},
		}
	}
	if fromTopic == targetTopic {
		return Reply{}
	}
	return Reply{
		Text:    "Closed and cleared topic.",
		Buttons: [][]Button{{{Text: "Sessions", Data: "cmd:sessions"}}},
	}
}

func (s *Service) finishClose(ctx context.Context, chatID, fromTopic, targetTopic int64, session string, deleteTopic bool) Reply {
	if deleteTopic && targetTopic != 0 {
		if err := s.tg.DeleteTopic(ctx, chatID, targetTopic); err != nil {
			log.Printf("/close delete topic=%d error: %v", targetTopic, err)
			return Reply{
				Text:    fmt.Sprintf("Closed %s and cleared screen. (Could not delete topic: %s)", session, Escape(err.Error())),
				Buttons: stoppedButtons(session),
			}
		}
		// Topic is deleted; do not send a reply into a deleted topic.
		if fromTopic == targetTopic {
			return Reply{}
		}
		return Reply{
			Text:    fmt.Sprintf("Closed and cleared topic for %s. (tmux session is still running.)", session),
			Buttons: [][]Button{{{Text: "Sessions", Data: "cmd:sessions"}}},
		}
	}
	return Reply{
		Text:    fmt.Sprintf("Closed %s and cleared screen. (tmux session is still running.)", session),
		Buttons: stoppedButtons(session),
	}
}

func (s *Service) activeCard() Reply {
	streams := s.watcher.list()
	if len(streams) == 0 {
		return Reply{
			Text:    "No active attached sessions.",
			Buttons: [][]Button{{{Text: "Sessions", Data: "cmd:sessions"}}},
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<b>Active attached sessions (%d/%d)</b>:\n", len(streams), maxConcurrentStreams)
	var rows [][]Button
	for _, st := range streams {
		if st.TopicID != 0 {
			fmt.Fprintf(&b, "- <code>%s</code> (topic %d)\n", st.Session, st.TopicID)
		} else {
			fmt.Fprintf(&b, "- <code>%s</code> (main chat)\n", st.Session)
		}
		rows = append(rows, []Button{
			{Text: "Close " + st.Session, Data: fmt.Sprintf("close:%d", st.TopicID)},
		})
	}
	rows = append(rows, []Button{
		{Text: "Close All", Data: "close:all"},
		{Text: "Sessions", Data: "cmd:sessions"},
	})
	return Reply{
		Text:    strings.TrimRight(b.String(), "\n"),
		Buttons: rows,
	}
}

func (s *Service) runWatch(ctx context.Context, entry *streamEntry) {
	chatID, topicID, name := entry.chatID, entry.topicID, entry.session
	live := fmt.Sprintf(watchLiveHeader, name)
	stopped := fmt.Sprintf(watchStoppedHeader, name)
	buttons := liveButtons(name, topicID)

	snapshot := func() (string, string, error) {
		out, err := s.Tmux(ctx, "capture-pane", "-p", "-q", "-t", "="+name, "-S", "-40", "-e")
		if err != nil {
			return "", "", err
		}
		plain, htmlBody := renderScreen(out, 3600)
		return plain, htmlBody, nil
	}

	screen, screenHTML, err := snapshot()
	if err != nil {
		_, _ = s.tg.Send(ctx, chatID, topicID, Escape(err.Error()), nil)
		if s.watcher.isOwner(topicID, entry.owner) {
			s.unbind(topicID)
		}
		return
	}
	var messageID int64
	_, err = s.call(ctx, func() error {
		var err error
		messageID, err = s.tg.Send(ctx, chatID, topicID, live+screenHTML, buttons)
		return err
	})
	if err != nil {
		log.Printf("/attach send session=%s topic=%d error: %v", name, topicID, err)
		if s.watcher.isOwner(topicID, entry.owner) {
			s.unbind(topicID)
		}
		return
	}
	defer func() {
		// ctx is cancelled by now, so the final cleanup needs its own.
		if entry.clearOnStop.Load() {
			if err := s.tg.Delete(context.Background(), chatID, messageID); err != nil {
				log.Printf("/detach delete screen session=%s error: %v", name, err)
			}
			return
		}
		_, err := s.call(context.Background(), func() error {
			return s.tg.Edit(context.Background(), chatID, messageID, stopped+screenHTML, stoppedButtons(name))
		})
		if err != nil {
			log.Printf("/attach final edit session=%s error: %v", name, err)
		}
		if s.watcher.isOwner(topicID, entry.owner) {
			s.unbind(topicID)
		}
	}()

	baseInterval := min(watchEvery*time.Duration(max(1, s.watcher.count())), watchSlowest)
	ticker := time.NewTicker(baseInterval)
	defer ticker.Stop()
	interval, shown, key := baseInterval, time.Now(), quiet(screen)
	var limited time.Time     // the last 429, zero until the first one
	var failedSince time.Time // start of the current run of failed ticks
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if slowed := pace(interval, time.Since(limited)); slowed != interval {
			interval = slowed
			ticker.Reset(interval)
			log.Printf("/attach session=%s: editing every %s", name, interval)
		}
		next, nextHTML, err := snapshot()
		if err == nil && (next != screen || nextHTML != screenHTML) {
			// Animation alone is refreshed on the heartbeat, so that a long
			// wait still shows a moving timer.
			now := time.Now()
			if nextKey := quiet(next); nextKey != key || now.Sub(shown) >= watchHeartbeat {
				var waits int
				waits, err = s.call(ctx, func() error { return s.tg.Edit(ctx, chatID, messageID, live+nextHTML, buttons) })
				if err == nil {
					if waits > 0 {
						limited = now
					}
					screen, screenHTML, shown, key = next, nextHTML, now, nextKey
				}
			}
		}
		if err == nil {
			failedSince = time.Time{}
			continue
		}
		log.Printf("/attach session=%s error: %v", name, err)
		// tmux or Telegram has to be down for a while before a stream gives up.
		if failedSince.IsZero() {
			failedSince = time.Now()
		}
		if !failedSince.Add(watchGiveUp).After(time.Now()) {
			return
		}
	}
}
