package tmuxremote

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestParsePeekAndSend(t *testing.T) {
	if name, lines, err := parsePeek("a440"); err != nil || name != "a440" || lines != 80 {
		t.Fatalf("default peek: %q %d %v", name, lines, err)
	}
	if name, lines, err := parsePeek("a440 12"); err != nil || name != "a440" || lines != 12 {
		t.Fatalf("peek 12: %q %d %v", name, lines, err)
	}
	for _, bad := range []string{"", "a440 0", "a440 301", "a440 abc", "a440.x", "../x", "a440 12 extra"} {
		if _, _, err := parsePeek(bad); err == nil {
			t.Fatalf("/peek %q: want error", bad)
		}
	}

	if name, msg, err := parseSend("a440 continue\nand run tests"); err != nil || name != "a440" || msg != "continue and run tests" {
		t.Fatalf("/send: %q %q %v", name, msg, err)
	}
	if _, msg, err := parseSend("a440 -x hi"); err != nil || msg != "-x hi" {
		t.Fatalf("leading dash is message text: %q %v", msg, err)
	}
	for _, bad := range []string{"", "a440", "a440 ", "a440.x hi", "a440.x", "../x hi"} {
		if _, _, err := parseSend(bad); err == nil {
			t.Fatalf("/send %q: want error", bad)
		}
	}
}

func TestTidyPane(t *testing.T) {
	if got := tidyPane("  a  \t\n  b   \n\n\n", 3900); got != "  a\n  b" {
		t.Fatalf("got %q", got)
	}
	if got := tidyPane("   \n\n", 3900); got != "(empty screen)" {
		t.Fatalf("blank pane: got %q", got)
	}
	if got := tidyPane(strings.Repeat("x", 100)+"END", 60); got != "(showing tail of screen)\n"+strings.Repeat("x", 17)+"END" {
		t.Fatalf("tail cut: got %q", got)
	}
}

// fakeTmux records every tmux command and answers as if the pane runs prog.
func fakeTmux(prog string) (func(context.Context, ...string) (string, error), *[][]string) {
	calls := &[][]string{}
	return func(_ context.Context, argv ...string) (string, error) {
		*calls = append(*calls, argv)
		if argv[0] == "display" {
			return prog + "\n", nil
		}
		return "", nil
	}, calls
}

func typed(calls [][]string) [][]string {
	var out [][]string
	for _, c := range calls {
		if c[0] == "send-keys" || c[0] == "if" {
			out = append(out, c)
		}
	}
	return out
}

func TestSendGuardAndSequence(t *testing.T) {
	agents := map[string]bool{"claude": true}
	locked := &unlockState{}
	unlocked := &unlockState{until: time.Now().Add(5 * time.Minute)}

	cases := []struct {
		name, prog string
		unlock     *unlockState
		wantRefuse string
	}{
		{"shell locked", "bash", locked, "Refused:"},
		{"other program locked", "btop", locked, "Refused:"},
		{"shell unlocked", "bash", unlocked, ""},
		{"agent needs no unlock", "claude", locked, ""},
	}
	for _, tc := range cases {
		run, calls := fakeTmux(tc.prog)
		s := &Service{agents: agents, cfg: Config{UnlockMinutes: 10}, Tmux: run, unlock: tc.unlock}
		reply := s.send(context.Background(), "main echo hi", false)
		if tc.wantRefuse == "" && !strings.HasPrefix(reply, "Sent to ") {
			t.Fatalf("%s: want sent, got %q", tc.name, reply)
		}
		if tc.wantRefuse != "" {
			if !strings.HasPrefix(reply, tc.wantRefuse) || len(typed(*calls)) != 0 {
				t.Fatalf("%s: want refusal with nothing typed, got %q calls=%v", tc.name, reply, typed(*calls))
			}
			continue
		}
		want := [][]string{
			{"if", "-t", "=main", "-F", "#{pane_in_mode}", "send-keys -t =main -X cancel"},
			{"send-keys", "-t", "=main", "-l", "--", "echo hi"},
			{"send-keys", "-t", "=main", "Enter"},
		}
		if got := typed(*calls); strings.Join(flatten(got), ";") != strings.Join(flatten(want), ";") {
			t.Fatalf("%s: sequence\n got %v\nwant %v", tc.name, got, want)
		}
		if (*calls)[0][0] != "has-session" || (*calls)[0][2] != "=main" {
			t.Fatalf("%s: exact session check must come first, got %v", tc.name, (*calls)[0])
		}
	}
}

func TestSendKeyEnforcesUnlockGuard(t *testing.T) {
	run, calls := fakeTmux("bash")
	s := &Service{agents: map[string]bool{"claude": true}, cfg: Config{UnlockMinutes: 10}, Tmux: run, unlock: &unlockState{}}
	if _, err := s.sendKey(context.Background(), "main", "C-c"); err == nil || !strings.Contains(err.Error(), "Refused:") {
		t.Fatalf("locked shell must refuse quick key, got %v", err)
	}
	if len(typed(*calls)) != 0 {
		t.Fatalf("nothing may be sent to locked shell: %v", typed(*calls))
	}

	runAgent, agentCalls := fakeTmux("claude")
	s.Tmux = runAgent
	if msg, err := s.sendKey(context.Background(), "main", "Tab"); err != nil || !strings.Contains(msg, "Sent Tab to main") {
		t.Fatalf("agent quick key failed: %q %v", msg, err)
	}
	want := [][]string{
		{"if", "-t", "=main", "-F", "#{pane_in_mode}", "send-keys -t =main -X cancel"},
		{"send-keys", "-t", "=main", "Tab"},
	}
	if got := typed(*agentCalls); strings.Join(flatten(got), ";") != strings.Join(flatten(want), ";") {
		t.Fatalf("quick key sequence:\n got %v\nwant %v", got, want)
	}
	for _, arrow := range []string{"Up", "Down", "Left", "Right"} {
		if msg, err := s.sendKey(context.Background(), "main", arrow); err != nil || !strings.Contains(msg, "Sent "+arrow+" to main") {
			t.Fatalf("arrow key %s failed: %q %v", arrow, msg, err)
		}
	}
}

func flatten(calls [][]string) []string {
	var out []string
	for _, c := range calls {
		out = append(out, strings.Join(c, " "))
	}
	return out
}

func TestSendStopsWhenSessionIsMissing(t *testing.T) {
	calls := &[][]string{}
	run := func(_ context.Context, argv ...string) (string, error) {
		*calls = append(*calls, argv)
		return "", errors.New("tmux error: can't find session: nope")
	}
	s := &Service{agents: map[string]bool{"claude": true}, Tmux: run, unlock: &unlockState{}}
	reply := s.send(context.Background(), "nope hi", false)
	if !strings.Contains(reply, "can't find session") || len(*calls) != 1 {
		t.Fatalf("got %q calls=%v", reply, *calls)
	}
}
