package tmuxremote

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// tmuxSessionRe rejects anything tmux could read as a target other than a session name.
var tmuxSessionRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// Escape makes text literal inside an HTML message.
func Escape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// pre puts a captured pane in a monospace block, so columns stay aligned.
func pre(s string) string { return "<pre>" + Escape(s) + "</pre>" }

type sessionInfo struct {
	Name    string
	Program string
	Path    string
}

func parsePeek(arg string) (name string, lines int, err error) {
	name, n, _ := strings.Cut(strings.TrimSpace(arg), " ")
	if !tmuxSessionRe.MatchString(name) {
		return "", 0, errors.New("Usage: <code>/peek &lt;session&gt;</code> [lines 1-300]")
	}
	if lines, err = parseLines(n); err != nil {
		return "", 0, err
	}
	return name, lines, nil
}

// parseLines reads the optional line count. Empty means the default of 80.
func parseLines(n string) (int, error) {
	if n == "" {
		return 80, nil
	}
	v, err := strconv.Atoi(n)
	if err != nil || v < 1 || v > 300 {
		return 0, errors.New("Line count must be between 1 and 300.")
	}
	return v, nil
}

func parseSend(arg string) (name, msg string, err error) {
	name, msg, _ = strings.Cut(strings.TrimSpace(arg), " ")
	if !tmuxSessionRe.MatchString(name) || msg == "" {
		return "", "", errors.New("Usage: <code>/send &lt;session&gt; &lt;text&gt;</code>")
	}
	// A raw newline submits early and splits one prompt into several.
	msg = strings.Join(strings.Fields(msg), " ")
	return name, msg, nil
}

func (s *Service) listSessions(ctx context.Context) ([]sessionInfo, string, error) {
	out, err := s.Tmux(ctx, "list-panes", "-a", "-F", "#{session_name}\t#{pane_current_command}\t#{pane_current_path}")
	if err != nil {
		return nil, "", err
	}
	var sessions []sessionInfo
	seen := map[string]bool{}
	var lines []string
	for _, raw := range strings.Split(strings.TrimSpace(out), "\n") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		parts := strings.SplitN(raw, "\t", 3)
		name := parts[0]
		prog, path := "", ""
		if len(parts) > 1 {
			prog = parts[1]
		}
		if len(parts) > 2 {
			path = parts[2]
		}
		lines = append(lines, name+" | "+prog+" | "+path)
		if tmuxSessionRe.MatchString(name) && !seen[name] {
			seen[name] = true
			sessions = append(sessions, sessionInfo{Name: name, Program: prog, Path: path})
		}
	}
	// Truncate as plain text, so the cut never splits an entity, then format.
	listing := tidyPane(strings.Join(lines, "\n"), 3600)
	var b strings.Builder
	for _, line := range strings.Split(listing, "\n") {
		name, rest, _ := strings.Cut(line, " | ")
		fmt.Fprintf(&b, "<code>%s</code>", Escape(name))
		if rest != "" {
			b.WriteString(" | " + Escape(rest))
		}
		b.WriteByte('\n')
	}
	return sessions, strings.TrimSuffix(b.String(), "\n"), nil
}

func (s *Service) sessionsCard(ctx context.Context) Reply {
	sessions, listing, err := s.listSessions(ctx)
	if err != nil {
		return Reply{
			Text: Escape(err.Error()),
			Buttons: [][]Button{
				{{Text: "Refresh", Data: "cmd:sessions"}, {Text: "Help", Data: "cmd:help"}},
			},
		}
	}
	if len(sessions) == 0 {
		return Reply{
			Text: "<b>No tmux sessions found.</b>\nStart one on your host with: <code>tmux new -s work</code>",
			Buttons: [][]Button{
				{{Text: "Refresh", Data: "cmd:sessions"}},
			},
		}
	}
	var rows [][]Button
	var row []Button
	for _, sess := range sessions {
		label := fmt.Sprintf("Attach: %s (%s)", sess.Name, sess.Program)
		row = append(row, Button{Text: label, Data: "attach:" + sess.Name})
		if len(row) == 2 {
			rows = append(rows, row)
			row = nil
		}
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	rows = append(rows, []Button{
		{Text: "Active Streams", Data: "cmd:active"},
		{Text: "Refresh", Data: "cmd:sessions"},
	})
	return Reply{
		Text:    "<b>tmux sessions</b>\nTap a session to attach:\n\n" + listing,
		Buttons: rows,
	}
}

func (s *Service) peek(ctx context.Context, arg string) string {
	name, lines, err := parsePeek(arg)
	if err != nil {
		return err.Error()
	}
	// The leading = pins the name to an exact match, because a bare -t name
	// also matches a prefix (e.g. "a4" would hit "a440").
	if _, err := s.Tmux(ctx, "has-session", "-t", "="+name); err != nil {
		return Escape(err.Error())
	}
	out, err := s.Tmux(ctx, "capture-pane", "-p", "-q", "-t", "="+name, "-S", "-"+strconv.Itoa(lines), "-e")
	if err != nil {
		return Escape(err.Error())
	}
	_, htmlBody := renderScreen(out, 3900)
	return htmlBody
}

func (s *Service) authorizePane(ctx context.Context, name string) (string, string, bool) {
	if _, err := s.Tmux(ctx, "has-session", "-t", "="+name); err != nil {
		return "", Escape(err.Error()), false
	}
	prog, err := s.Tmux(ctx, "display", "-p", "-t", "="+name, "#{pane_current_command}")
	if err != nil {
		return "", Escape(err.Error()), false
	}
	prog = strings.TrimSpace(prog)
	via, ok := s.unlock.authorize(prog, s.agents, time.Now())
	if !ok {
		return prog, fmt.Sprintf(
			"Refused: session %s is running %s. Send <code>/unlock &lt;code&gt;</code> first (unlocks for %d min).",
			name, Escape(prog), s.cfg.UnlockMinutes,
		), false
	}
	return prog + ":" + via, "", true
}

// send types one line into a session and presses Enter. Allowlisted harness
// programs can be typed into freely; anything else, such as a plain shell,
// requires /unlock first.
func (s *Service) send(ctx context.Context, arg string, quiet bool) string {
	name, msg, err := parseSend(arg)
	if err != nil {
		return err.Error()
	}
	authInfo, refusal, ok := s.authorizePane(ctx, name)
	log.Printf("/send session=%s auth=%s allowed=%v text=%q", name, authInfo, ok, msg)
	if !ok {
		return refusal
	}
	for _, argv := range [][]string{
		// A pane in copy mode (mouse scroll) routes keys through its own key
		// table instead of the app, so leave the mode before typing.
		{"if", "-t", "=" + name, "-F", "#{pane_in_mode}", "send-keys -t =" + name + " -X cancel"},
		{"send-keys", "-t", "=" + name, "-l", "--", msg},
		{"send-keys", "-t", "=" + name, "Enter"},
	} {
		if _, err := s.Tmux(ctx, argv...); err != nil {
			return Escape(err.Error())
		}
	}
	if quiet {
		return ""
	}
	return "Sent to " + name + ". Use <code>/peek " + name + "</code> to inspect output."
}

// allowedQuickKeys restricts inline-button keys to a safe fixed set.
var allowedQuickKeys = map[string][]string{
	"Enter":  {"Enter"},
	"Tab":    {"Tab"},
	"y":      {"y", "Enter"},
	"Escape": {"Escape"},
	"C-c":    {"C-c"},
	"Up":     {"Up"},
	"Down":   {"Down"},
	"Left":   {"Left"},
	"Right":  {"Right"},
}

// sendKey sends a single allowlisted control key to a session through the same
// authorization guard as send.
func (s *Service) sendKey(ctx context.Context, name, key string) (string, error) {
	if !tmuxSessionRe.MatchString(name) {
		return "", errors.New("Invalid session name.")
	}
	keys, ok := allowedQuickKeys[key]
	if !ok {
		return "", errors.New("Unsupported key.")
	}
	authInfo, refusal, allowed := s.authorizePane(ctx, name)
	log.Printf("quick-key session=%s key=%s auth=%s allowed=%v", name, key, authInfo, allowed)
	if !allowed {
		return "", errors.New(refusal)
	}
	steps := [][]string{
		{"if", "-t", "=" + name, "-F", "#{pane_in_mode}", "send-keys -t =" + name + " -X cancel"},
	}
	for _, k := range keys {
		steps = append(steps, []string{"send-keys", "-t", "=" + name, k})
	}
	for _, argv := range steps {
		if _, err := s.Tmux(ctx, argv...); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("Sent %s to %s", key, name), nil
}

// TmuxOut runs one tmux command and returns its output, or tmux's own error text.
func TmuxOut(ctx context.Context, argv ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "tmux", argv...).Output()
	if err == nil {
		return string(out), nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) && len(ee.Stderr) > 0 {
		return "", fmt.Errorf("tmux error: %s", strings.TrimSpace(string(ee.Stderr)))
	}
	return "", fmt.Errorf("tmux error: %w", err)
}

// tidyPane strips the right-hand padding and empty bottom lines tmux pads a capture
// with, then keeps the newest maxRunes runes so the reply fits one Telegram message.
func tidyPane(s string, maxRunes int) string {
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \t")
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	s = strings.Join(lines, "\n")
	if r := []rune(s); len(r) > maxRunes {
		s = "(showing tail of screen)\n" + string(r[len(r)-(maxRunes-40):])
	}
	if s == "" {
		return "(empty screen)"
	}
	return s
}
