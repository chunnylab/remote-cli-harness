package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/chunnylab/remote-cli-harness/internal/tmuxremote"
)

type tgAudioFile struct {
	FileID   string `json:"file_id"`
	Duration int    `json:"duration"`
	MimeType string `json:"mime_type"`
}

func (a *App) sttConfigured() bool {
	return a.cfg.STTCmd != "" || a.cfg.STTModel != ""
}

func (a *App) sttStatus() string {
	if a.cfg.STTCmd != "" {
		return "on-demand (custom command)"
	}
	if a.cfg.STTModel != "" {
		bin := a.cfg.STTBin
		if bin == "" {
			bin = "typhoon-asr"
		}
		return fmt.Sprintf("on-demand (%s: %s)", filepath.Base(bin), filepath.Base(a.cfg.STTModel))
	}
	return "disabled"
}

func (a *App) onVoiceMessage(ctx context.Context, msg *tgMessage) {
	ctx = withReplyTopic(ctx, msg.MessageThreadID)
	chatID := msg.Chat.ID
	if !a.isAllowed(chatID) {
		log.Printf("Blocked unauthorized voice chat_id=%d", chatID)
		return
	}
	if !msg.Chat.IsForum {
		log.Printf("Rejected non-forum voice chat_id=%d type=%s", chatID, msg.Chat.Type)
		_ = a.sendReply(ctx, chatID, topicsRequiredReply(msg.Chat))
		return
	}
	a.trackMessage(chatID, msg.MessageThreadID, msg.MessageID)

	if !a.sttConfigured() {
		_ = a.sendReply(ctx, chatID, tmuxremote.Reply{
			Text: "Voice transcription is not configured. Set STT_MODEL (or STT_CMD) in .env.",
		})
		return
	}

	audio := msg.Voice
	if audio == nil {
		audio = msg.Audio
	}
	if audio == nil || audio.FileID == "" {
		return
	}

	tmpDir, err := os.MkdirTemp("", "remote-cli-stt-*")
	if err != nil {
		_ = a.sendReply(ctx, chatID, tmuxremote.Reply{
			Text: fmt.Sprintf("Voice error: %s", tmuxremote.Escape(err.Error())),
		})
		return
	}
	defer os.RemoveAll(tmpDir)

	sttCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	srcPath, err := a.downloadTelegramFile(sttCtx, audio.FileID, tmpDir)
	if err != nil {
		_ = a.sendReply(ctx, chatID, tmuxremote.Reply{
			Text: fmt.Sprintf("Voice download failed: %s", tmuxremote.Escape(err.Error())),
		})
		return
	}

	started := time.Now()
	text, err := transcribeAudio(sttCtx, a.cfg, srcPath, tmpDir)
	if err != nil {
		_ = a.sendReply(ctx, chatID, tmuxremote.Reply{
			Text: fmt.Sprintf("Transcription failed: %s", tmuxremote.Escape(err.Error())),
		})
		return
	}
	text = strings.TrimSpace(text)
	if text == "" {
		_ = a.sendReply(ctx, chatID, tmuxremote.Reply{
			Text: "Could not transcribe any speech from that audio.",
		})
		return
	}
	log.Printf("STT chat_id=%d topic_id=%d duration=%ds elapsed=%s chars=%d",
		chatID, msg.MessageThreadID, audio.Duration, time.Since(started).Round(time.Millisecond), len(text))

	if reply, handled := a.remote.Handle(ctx, tmuxremote.Message{
		ChatID:  chatID,
		TopicID: msg.MessageThreadID,
		ID:      msg.MessageID,
		Text:    text,
	}); handled {
		if reply.Text == "" && len(reply.Buttons) == 0 {
			return
		}
		msgText := fmt.Sprintf("🎙️ <i>%s</i>", tmuxremote.Escape(text))
		if reply.Text != "" {
			msgText += "\n\n" + reply.Text
		}
		_ = a.sendReply(ctx, chatID, tmuxremote.Reply{
			Text:    msgText,
			Buttons: reply.Buttons,
		})
		return
	}

	_ = a.sendReply(ctx, chatID, tmuxremote.Reply{
		Text: fmt.Sprintf("🎙️ <i>%s</i>\n\nAttach a tmux session to send voice prompts.", tmuxremote.Escape(text)),
		Buttons: [][]tmuxremote.Button{
			{
				{Text: "Sessions", Data: "cmd:sessions"},
				{Text: "Help", Data: "cmd:help"},
			},
		},
	})
}

func (a *App) downloadTelegramFile(ctx context.Context, fileID, dstDir string) (string, error) {
	data, err := a.tgAPI(ctx, "getFile", map[string]any{"file_id": fileID})
	if err != nil {
		return "", err
	}
	var resp struct {
		OK     bool `json:"ok"`
		Result struct {
			FilePath string `json:"file_path"`
		} `json:"result"`
	}
	if err := json.Unmarshal(data, &resp); err != nil || !resp.OK || resp.Result.FilePath == "" {
		return "", errors.New("telegram getFile returned no file_path")
	}

	base := a.apiBase
	if base == "" {
		base = "https://api.telegram.org"
	}
	fileURL := fmt.Sprintf("%s/file/bot%s/%s", strings.TrimRight(base, "/"), a.cfg.TelegramToken, resp.Result.FilePath)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL, nil)
	if err != nil {
		return "", unwrapURLError(err)
	}
	httpResp, err := a.httpClient.Do(req)
	if err != nil {
		return "", unwrapURLError(err)
	}
	defer httpResp.Body.Close()
	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		return "", fmt.Errorf("telegram file HTTP %d", httpResp.StatusCode)
	}

	ext := filepath.Ext(resp.Result.FilePath)
	if ext == "" {
		ext = ".ogg"
	}
	dstPath := filepath.Join(dstDir, "input"+ext)
	f, err := os.Create(dstPath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := io.Copy(f, io.LimitReader(httpResp.Body, 50<<20)); err != nil {
		return "", err
	}
	return dstPath, nil
}

func unwrapURLError(err error) error {
	var uerr *url.Error
	if errors.As(err, &uerr) {
		return uerr.Err
	}
	return err
}

func transcribeAudio(ctx context.Context, cfg *Config, srcPath, workDir string) (string, error) {
	if cfg.STTCmd != "" {
		wavPath := filepath.Join(workDir, "audio.wav")
		if err := convertToWav16k(ctx, srcPath, wavPath); err != nil {
			return "", err
		}
		return runCustomSTT(ctx, cfg.STTCmd, wavPath)
	}

	if cfg.STTModel == "" {
		return "", errors.New("STT_MODEL is not set")
	}
	bin := cfg.STTBin
	if bin == "" {
		bin = "typhoon-asr"
	}

	chunkSec := cfg.STTChunkSeconds
	if chunkSec <= 0 {
		chunkSec = 25
	}
	chunks, err := segmentToWav16k(ctx, srcPath, workDir, chunkSec)
	if err != nil {
		return "", err
	}

	args := []string{"transcribe", "--model", cfg.STTModel}
	if cfg.STTKeywords != "" {
		args = append(args, "--keywords", cfg.STTKeywords)
	}
	args = append(args, chunks...)

	cmd := exec.CommandContext(ctx, bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg == "" {
			errMsg = err.Error()
		}
		return "", fmt.Errorf("%s: %s", filepath.Base(bin), errMsg)
	}
	return parseSTTOutput(stdout.String()), nil
}

func convertToWav16k(ctx context.Context, srcPath, dstPath string) error {
	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-y", "-hide_banner", "-loglevel", "error",
		"-i", srcPath,
		"-ar", "16000", "-ac", "1", "-c:a", "pcm_s16le",
		dstPath,
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ffmpeg: %s", strings.TrimSpace(stderr.String()))
	}
	return nil
}

func segmentToWav16k(ctx context.Context, srcPath, workDir string, chunkSec int) ([]string, error) {
	pattern := filepath.Join(workDir, "chunk_%03d.wav")
	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-y", "-hide_banner", "-loglevel", "error",
		"-i", srcPath,
		"-ar", "16000", "-ac", "1", "-c:a", "pcm_s16le",
		"-f", "segment", "-segment_time", fmt.Sprintf("%d", chunkSec),
		pattern,
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg: %s", strings.TrimSpace(stderr.String()))
	}
	chunks, err := filepath.Glob(filepath.Join(workDir, "chunk_*.wav"))
	if err != nil {
		return nil, err
	}
	sort.Strings(chunks)
	if len(chunks) == 0 {
		return nil, errors.New("ffmpeg produced no audio chunks")
	}
	return chunks, nil
}

func runCustomSTT(ctx context.Context, cmdTemplate, wavPath string) (string, error) {
	var shellCmd string
	if strings.Contains(cmdTemplate, "{wav}") {
		shellCmd = strings.ReplaceAll(cmdTemplate, "{wav}", shellQuote(wavPath))
	} else {
		shellCmd = cmdTemplate + " " + shellQuote(wavPath)
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", shellCmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		errMsg := strings.TrimSpace(stderr.String())
		if errMsg == "" {
			errMsg = err.Error()
		}
		return "", fmt.Errorf("stt command: %s", errMsg)
	}
	return parseSTTOutput(stdout.String()), nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func parseSTTOutput(out string) string {
	var parts []string
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "{") {
			var obj struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal([]byte(line), &obj); err == nil {
				if t := strings.TrimSpace(obj.Text); t != "" {
					parts = append(parts, t)
				}
				continue
			}
		}
		parts = append(parts, line)
	}
	return strings.Join(parts, " ")
}
