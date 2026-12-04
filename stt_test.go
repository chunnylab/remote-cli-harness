package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/chunnylab/remote-cli-harness/internal/tmuxremote"
)

func TestParseSTTOutput(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "single json line",
			in:   `{"audio_s":3.7,"file":"chunk_000.wav","text":"ทดสอบระบบแปลงเสียง"}` + "\n",
			want: "ทดสอบระบบแปลงเสียง",
		},
		{
			name: "multi-chunk jsonl",
			in:   `{"text":"สวัสดีครับ"}` + "\n" + `{"text":"  "}` + "\n" + `{"text":"ช่วยเช็คโค้ดให้หน่อย"}` + "\n",
			want: "สวัสดีครับ ช่วยเช็คโค้ดให้หน่อย",
		},
		{
			name: "plain text fallback",
			in:   "hello world\n",
			want: "hello world",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseSTTOutput(tc.in); got != tc.want {
				t.Fatalf("parseSTTOutput() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRunCustomSTT(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	wav := filepath.Join(dir, "sample.wav")
	if err := os.WriteFile(wav, []byte("RIFF"), 0600); err != nil {
		t.Fatal(err)
	}

	got, err := runCustomSTT(context.Background(), `printf '{"text":"ok %s"}\n' {wav}`, wav)
	if err != nil {
		t.Fatalf("runCustomSTT() error = %v", err)
	}
	want := "ok " + wav
	if got != want {
		t.Fatalf("runCustomSTT() = %q, want %q", got, want)
	}
}

func TestOnVoiceMessageFlow(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}

	wavDir := t.TempDir()
	wavPath := filepath.Join(wavDir, "tone.wav")
	if out, err := exec.Command("ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "anullsrc=r=16000:cl=mono", "-t", "0.2", wavPath).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg generate tone failed: %v (%s)", err, string(out))
	}
	wavBytes, err := os.ReadFile(wavPath)
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var sent []struct {
		Text     string `json:"text"`
		ThreadID int64  `json:"message_thread_id"`
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bottok/getFile":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"result": map[string]any{"file_path": "voice/clip.wav"},
			})
		case "/file/bottok/voice/clip.wav":
			_, _ = w.Write(wavBytes)
		case "/bottok/sendMessage":
			var body struct {
				Text     string `json:"text"`
				ThreadID int64  `json:"message_thread_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			sent = append(sent, body)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"result": map[string]any{"message_id": 99},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	app := &App{
		cfg: &Config{
			TelegramToken:  "tok",
			AllowedChatIDs: map[int64]bool{123: true},
			STTCmd:         `printf '{"text":"ทดสอบส่งเสียง"}\n'`,
		},
		httpClient: srv.Client(),
		apiBase:    srv.URL,
	}
	remote, err := tmuxremote.New(tmuxremote.Config{AgentPrograms: []string{"*"}}, app)
	if err != nil {
		t.Fatal(err)
	}
	app.remote = remote

	app.onVoiceMessage(context.Background(), &tgMessage{
		MessageID:       10,
		MessageThreadID: 159,
		Chat:            tgChat{ID: 123, Type: "supergroup", IsForum: true},
		Voice:           &tgAudioFile{FileID: "file-1", Duration: 1},
	})

	mu.Lock()
	defer mu.Unlock()
	if len(sent) != 1 || !strings.Contains(sent[0].Text, "ทดสอบส่งเสียง") || sent[0].ThreadID != 159 {
		t.Fatalf("sent = %#v, want transcript in topic 159", sent)
	}
}

func TestOnVoiceMessageLiveTopicSilent(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}

	wavDir := t.TempDir()
	wavPath := filepath.Join(wavDir, "tone.wav")
	if out, err := exec.Command("ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "anullsrc=r=16000:cl=mono", "-t", "0.2", wavPath).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg generate tone failed: %v (%s)", err, string(out))
	}
	wavBytes, err := os.ReadFile(wavPath)
	if err != nil {
		t.Fatal(err)
	}

	binDir := t.TempDir()
	tmuxLog := filepath.Join(binDir, "tmux.log")
	tmuxBin := filepath.Join(binDir, "tmux")
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$*\" >> \"" + tmuxLog + "\"\n" +
		"case \"$1\" in\n" +
		"  list-sessions) printf 'dev\\t1\\n' ;;\n" +
		"  display-message) printf 'claude\\n' ;;\n" +
		"  capture-pane) printf 'ready>\\n' ;;\n" +
		"esac\n"
	if err := os.WriteFile(tmuxBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	var mu sync.Mutex
	var sent []string
	var deleted []int64

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bottok/getFile":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"result": map[string]any{"file_path": "voice/clip.wav"},
			})
		case "/file/bottok/voice/clip.wav":
			_, _ = w.Write(wavBytes)
		case "/bottok/sendMessage":
			var body struct {
				Text string `json:"text"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			sent = append(sent, body.Text)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":     true,
				"result": map[string]any{"message_id": 99},
			})
		case "/bottok/editMessageText", "/bottok/editForumTopic":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": true})
		case "/bottok/deleteMessage":
			var body struct {
				MessageID int64 `json:"message_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			deleted = append(deleted, body.MessageID)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	app := &App{
		cfg: &Config{
			TelegramToken:  "tok",
			AllowedChatIDs: map[int64]bool{123: true},
			STTCmd:         `printf '{"text":"ทดสอบส่งเสียง"}\n'`,
		},
		httpClient: srv.Client(),
		apiBase:    srv.URL,
	}
	remote, err := tmuxremote.New(tmuxremote.Config{AgentPrograms: []string{"*"}}, app)
	if err != nil {
		t.Fatal(err)
	}
	app.remote = remote

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Attach topic 159 to tmux session "dev" so a live stream is on air.
	if _, handled := app.remote.Handle(ctx, tmuxremote.Message{
		ChatID:  123,
		TopicID: 159,
		Text:    "/attach dev",
	}); !handled {
		t.Fatal("expected /attach dev to be handled")
	}

	app.onVoiceMessage(ctx, &tgMessage{
		MessageID:       10,
		MessageThreadID: 159,
		Chat:            tgChat{ID: 123, Type: "supergroup", IsForum: true},
		Voice:           &tgAudioFile{FileID: "file-1", Duration: 1},
	})

	mu.Lock()
	sentCopy := append([]string(nil), sent...)
	deletedCopy := append([]int64(nil), deleted...)
	mu.Unlock()

	for _, s := range sentCopy {
		if strings.Contains(s, "🎙️") || strings.Contains(s, "ทดสอบส่งเสียง") {
			t.Fatalf("expected no chat transcript when live topic is on air, got %q", s)
		}
	}
	foundDelete := false
	for _, id := range deletedCopy {
		if id == 10 {
			foundDelete = true
		}
	}
	if !foundDelete {
		t.Fatalf("expected voice message 10 to be deleted, deleted=%#v", deletedCopy)
	}
	rawLog, err := os.ReadFile(tmuxLog)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawLog), "send-keys -t =dev -l -- ทดสอบส่งเสียง") {
		t.Fatalf("expected tmux send-keys with transcript, log=%q", string(rawLog))
	}
}
