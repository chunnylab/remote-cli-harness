// Package tmuxremote reads and types into local tmux sessions on behalf of one
// Telegram chat, so a phone can follow and control work running in CLI coding
// agents.
//
// It is a library, not a program: one process must own a Telegram bot token,
// so the host that polls Telegram passes it the commands. Nothing here calls
// an AI. Each command maps to fixed tmux steps.
package tmuxremote

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Button is one inline keyboard button on a Telegram card.
type Button struct {
	Text string
	Data string
}

// Reply is a message and optional inline keyboard card returned to the host.
// Text is Telegram HTML for parse_mode HTML, as are the toasts and Help.
type Reply struct {
	Text    string
	Buttons [][]Button
}

// Telegram is the small part of the Telegram Bot API live streaming needs.
type Telegram interface {
	// Send posts one message and returns its ID. A non-zero threadID sends it
	// into that topic of the chat instead of the main conversation.
	Send(ctx context.Context, chatID, threadID int64, text string, buttons [][]Button) (int64, error)
	// Edit replaces the text and optional buttons of a message the bot sent.
	Edit(ctx context.Context, chatID, messageID int64, text string, buttons [][]Button) error
	// Delete removes a message of the chat.
	Delete(ctx context.Context, chatID, messageID int64) error
	// CreateTopic creates a forum topic in a supergroup or threaded bot chat and
	// returns its topic ID. Return (0, err) when topics are not supported.
	CreateTopic(ctx context.Context, chatID int64, name string) (int64, error)
	// EditTopic renames an existing forum topic so its tab title matches the
	// attached tmux session name.
	EditTopic(ctx context.Context, chatID, topicID int64, name string) error
	// DeleteTopic deletes a forum topic and clears its history.
	DeleteTopic(ctx context.Context, chatID, topicID int64) error
}

// Config is given by the host, usually from its .env.
type Config struct {
	// AgentPrograms may be typed into without an unlock. Empty means claude.
	AgentPrograms []string
	// UnlockMinutes is how long one /unlock lasts. Zero means 10.
	UnlockMinutes int
	// TOTPSecret is the Base32 key of the user's authenticator. Empty disables /unlock.
	TOTPSecret string
	// StreamTopicID is the fallback topic /attach posts into when dynamic topic
	// creation is unavailable. Zero means the main conversation.
	StreamTopicID int64
}

// Service handles the tmux commands of one Telegram bot.
type Service struct {
	cfg     Config
	agents  map[string]bool
	tg      Telegram
	unlock  *unlockState
	watcher *watcher

	mu    sync.Mutex
	bound map[int64]string // topic -> the session currently attached there

	// Tmux runs one tmux command and returns its output. Tests replace it.
	Tmux func(ctx context.Context, argv ...string) (string, error)
}

// New validates the config and returns a ready service.
func New(cfg Config, tg Telegram) (*Service, error) {
	if len(cfg.AgentPrograms) == 0 {
		cfg.AgentPrograms = []string{"claude"}
	}
	if cfg.UnlockMinutes == 0 {
		cfg.UnlockMinutes = 10
	}
	if cfg.UnlockMinutes < 1 || cfg.UnlockMinutes > 120 {
		return nil, fmt.Errorf("UNLOCK_MINUTES must be between 1 and 120")
	}
	if cfg.StreamTopicID < 0 {
		return nil, fmt.Errorf("WATCH_TOPIC_ID must be a positive number")
	}
	secret, err := parseTOTPSecret(cfg.TOTPSecret)
	if err != nil {
		return nil, err
	}
	agents := make(map[string]bool, len(cfg.AgentPrograms))
	for _, p := range cfg.AgentPrograms {
		agents[p] = true
	}
	return &Service{
		cfg:     cfg,
		agents:  agents,
		tg:      tg,
		unlock:  &unlockState{secret: secret},
		bound:   map[int64]string{},
		watcher: &watcher{},
		Tmux:    TmuxOut,
	}, nil
}

// Message is one text message the host received from the chat.
type Message struct {
	ChatID int64
	// TopicID is the topic the message came from. Zero is the main conversation.
	TopicID int64
	// ID is the message ID Telegram gave it, or zero when it cannot be deleted.
	ID   int64
	Text string
}

// Callback is one inline keyboard button press from Telegram.
type Callback struct {
	ChatID    int64
	TopicID   int64
	MessageID int64
	Data      string
}

// ActiveCount reports how many live tmux streams are currently attached.
func (s *Service) ActiveCount() int {
	if s.watcher == nil {
		return 0
	}
	return s.watcher.count()
}

// Handle runs one command and returns its reply. handled is false when the text
// is not one of this package's commands, so the host can pass the text on.
func (s *Service) Handle(ctx context.Context, m Message) (reply Reply, handled bool) {
	live := s.watcher.onAir(m.TopicID)
	reply, handled = s.command(ctx, m.ChatID, m.TopicID, m.Text, live)
	// While a live screen is shown in this chat or topic, delete the user's
	// typed message so the screen stays pinned at the bottom.
	if handled && m.ID != 0 && s.watcher.onAir(m.TopicID) {
		if err := s.tg.Delete(ctx, m.ChatID, m.ID); err != nil {
			log.Printf("delete message=%d error: %v", m.ID, err)
		}
	}
	return
}

// HandleCallback processes an inline keyboard button tap.
func (s *Service) HandleCallback(ctx context.Context, cb Callback) (reply Reply, toast string, handled bool) {
	data := strings.TrimSpace(cb.Data)
	switch {
	case data == "cmd:sessions":
		return s.sessionsCard(ctx), "Sessions refreshed", true
	case data == "cmd:active":
		return s.activeCard(), "Active streams", true
	case data == "cmd:help":
		return s.HelpCard(), "Command guide", true
	case strings.HasPrefix(data, "attach:"):
		session := strings.TrimPrefix(data, "attach:")
		r, err := s.attach(ctx, cb.ChatID, cb.TopicID, session)
		if err != nil {
			msg := Escape(err.Error())
			return Reply{Text: msg}, msg, true
		}
		return r, "Attached to " + session, true
	case data == "detach:all":
		return s.detach(ctx, cb.ChatID, cb.TopicID, "all", false), "Detached all sessions", true
	case strings.HasPrefix(data, "detach:"):
		topicID, err := strconv.ParseInt(strings.TrimPrefix(data, "detach:"), 10, 64)
		if err != nil {
			return Reply{}, "Invalid topic", true
		}
		return s.detachByTopic(ctx, cb.ChatID, cb.TopicID, topicID, false), "Detached", true
	case strings.HasPrefix(data, "close:"):
		topicID, err := strconv.ParseInt(strings.TrimPrefix(data, "close:"), 10, 64)
		if err != nil {
			return Reply{}, "Invalid topic", true
		}
		return s.detachByTopic(ctx, cb.ChatID, cb.TopicID, topicID, true), "Closed", true
	case strings.HasPrefix(data, "key:"):
		rest := strings.TrimPrefix(data, "key:")
		session, key, ok := strings.Cut(rest, ":")
		if !ok {
			return Reply{}, "Invalid key action", true
		}
		msg, err := s.sendKey(ctx, session, key)
		if err != nil {
			msg = Escape(err.Error())
			return Reply{Text: msg}, msg, true
		}
		return Reply{}, msg, true
	}
	return Reply{}, "", false
}

func (s *Service) detachByTopic(ctx context.Context, chatID, fromTopic, targetTopic int64, deleteTopic bool) Reply {
	entry, ok := s.watcher.stopTopic(targetTopic, true)
	if !ok {
		s.unbind(targetTopic)
		return Reply{
			Text:    "No active stream to detach.",
			Buttons: [][]Button{{{Text: "Sessions", Data: "cmd:sessions"}}},
		}
	}
	waitDone(entry)
	s.unbind(entry.topicID)

	if deleteTopic && entry.topicID != 0 {
		if err := s.tg.DeleteTopic(ctx, chatID, entry.topicID); err != nil {
			log.Printf("/close delete topic=%d error: %v", entry.topicID, err)
			return Reply{
				Text:    fmt.Sprintf("Detached from %s and cleared screen. (Could not delete topic: %s)", entry.session, Escape(err.Error())),
				Buttons: stoppedButtons(entry.session),
			}
		}
		if fromTopic == entry.topicID {
			return Reply{}
		}
		return Reply{
			Text:    fmt.Sprintf("Closed and cleared topic for %s. (tmux session is still running.)", entry.session),
			Buttons: [][]Button{{{Text: "Sessions", Data: "cmd:sessions"}}},
		}
	}
	return Reply{
		Text:    fmt.Sprintf("Detached from %s and cleared screen. (tmux session is still running.)", entry.session),
		Buttons: stoppedButtons(entry.session),
	}
}

// normalizeCmd strips an optional @botusername suffix from Telegram group commands.
func normalizeCmd(cmd string) string {
	if strings.HasPrefix(cmd, "/") {
		if base, _, ok := strings.Cut(cmd, "@"); ok {
			return base
		}
	}
	return cmd
}

func (s *Service) command(ctx context.Context, chatID, threadID int64, text string, live bool) (reply Reply, handled bool) {
	text = strings.TrimSpace(text)
	rawCmd, arg, _ := strings.Cut(text, " ")
	cmd := normalizeCmd(rawCmd)
	session := s.binding(threadID)

	switch {
	// Inside an attached topic or chat, plain text goes straight to that tmux
	// session. Prefix with // to forward a slash command (for example //compact).
	case session != "" && strings.HasPrefix(text, "//"):
		cmd, arg = "/send", session+" "+strings.TrimPrefix(text, "/")
	case session != "" && !strings.HasPrefix(text, "/"):
		cmd, arg = "/send", session+" "+text
	case cmd == "/send" && session != "":
		if _, _, err := parseSend(arg); err != nil {
			arg = session + " " + arg
		}
	}

	switch cmd {
	case "/sessions", "/ls":
		return s.sessionsCard(ctx), true
	case "/peek":
		return Reply{Text: s.peek(ctx, arg)}, true
	case "/attach":
		r, err := s.attach(ctx, chatID, threadID, arg)
		if err != nil {
			return Reply{
				Text:    Escape(err.Error()),
				Buttons: [][]Button{{{Text: "Sessions", Data: "cmd:sessions"}}},
			}, true
		}
		return r, true
	case "/detach":
		return s.detach(ctx, chatID, threadID, arg, false), true
	case "/close":
		return s.detach(ctx, chatID, threadID, arg, true), true
	case "/active":
		return s.activeCard(), true
	case "/send":
		// When a live screen is on air, the result appears on it directly.
		return Reply{Text: s.send(ctx, arg, live)}, true
	case "/unlock":
		return Reply{Text: s.unlock.tryUnlock(arg, time.Now(), s.cfg.UnlockMinutes)}, true
	case "/lock":
		s.unlock.lock()
		return Reply{Text: "Locked. Input to non-harness panes requires /unlock again."}, true
	}
	return Reply{}, false
}

// binding is the session currently attached to a topic, or "" when there is none.
func (s *Service) binding(topic int64) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bound[topic]
}

func (s *Service) bind(topic int64, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bound == nil {
		s.bound = map[int64]string{}
	}
	s.bound[topic] = name
}

func (s *Service) unbind(topic int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.bound, topic)
}

// Help returns the command lines for the host's /help.
func (s *Service) Help() string {
	programs := append([]string(nil), s.cfg.AgentPrograms...)
	sort.Strings(programs)
	body := "/sessions - List tmux sessions and attach with one tap (alias: /ls)\n" +
		"/attach <session> - Attach live view (opens a dedicated topic in Forum groups)\n" +
		"/detach [session|all] - Detach and clear the live screen (keeps tmux running)\n" +
		"/close [session|all] - Detach and delete the session topic\n" +
		"/active - Show all currently attached sessions\n" +
		"/peek <session> [1-300] - Capture recent lines without attaching (default: 80)\n" +
		"/send <session> <text> - Send one line and Enter to a session\n" +
		fmt.Sprintf("  Allowed without MFA: %s. Other programs require /unlock first.\n", strings.Join(programs, ", ")) +
		fmt.Sprintf("/unlock <6-digit-code> - Unlock non-harness panes for %d min\n", s.cfg.UnlockMinutes) +
		"/lock - Re-lock non-harness panes immediately\n\n" +
		"While attached, type directly in that chat or topic to send input to the tmux session (prefix // for slash commands)."
	return "<b>tmux commands</b>\n" + helpCmdRe.ReplaceAllString(Escape(body), "<code>$1</code> - ")
}

// helpCmdRe matches the command and its arguments at the start of a help line.
var helpCmdRe = regexp.MustCompile(`(?m)^(/[a-z]+.*?) - `)

// HelpCard returns the command guide with BotFather-style quick action buttons.
func (s *Service) HelpCard() Reply {
	return Reply{
		Text: s.Help(),
		Buttons: [][]Button{
			{
				{Text: "Sessions", Data: "cmd:sessions"},
				{Text: "Active Streams", Data: "cmd:active"},
			},
		},
	}
}
