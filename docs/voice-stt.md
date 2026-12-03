# Voice STT Plugin (Thai)

Send a voice note or audio file in Telegram and `remote-cli-harness` transcribes it locally on CPU, then sends the text straight to your attached `tmux` session. Audio never leaves your machine.

- **In a live attached topic**: The transcript goes straight into `tmux` and your voice message is deleted so the live screen stays pinned at the bottom without extra transcript messages.
- **Unattached or blocked**: If no session is attached or the pane is locked, the bot replies with the transcript and any status message.

## Why Typhoon ASR

The plugin uses [`typhoon-asr`](https://github.com/pongib/typhoon-asr-inference), a Rust CPU inference engine for [Typhoon ASR (`typhoon-asr-edge`)](https://huggingface.co/typhoon-ai/typhoon-asr-edge) by [typhoon-ai](https://huggingface.co/typhoon-ai):

- **On-demand**: Starts when a voice note arrives and exits immediately after transcription (0 idle CPU/RAM).
- **Compact**: 128 MB model directory, 315 MB peak RAM during transcription.
- **Fast on CPU**: No GPU and no Python required at runtime.

### Measurements (December 3, 2026, Intel Core i3-4150, 2C/4T, f32 kernels)

| Test | Result |
|---|---|
| 6 clips from `TVSpeech` (173 s total) | 7.1% character error rate, 12.3 s total transcription time |
| Peak memory (`/usr/bin/time -v`) | 315 MB |
| End-to-end Telegram voice notes (download + ffmpeg + load + transcribe) | 5 s in 0.66 s, 14 s in 1.00 s, 23 s in 1.92 s |

English words spoken inside Thai sentences are transcribed in Thai script by default. Use `STT_KEYWORDS` for English terms you say often:

```env
STT_KEYWORDS=tmux,claude,docker,disrupt = ดิสรับ | ดิสรัปต์,think tank = ติงแตง
```

`typhoon-asr-edge` (33M) is used by default because it is smaller (133 MB checkpoint vs 462 MB) and supports `STT_KEYWORDS` via its CTC head (`--model realtime` does not).

## Setup

- **Docker / Windows WSL2**: Included automatically by default (pass `-NoStt` to `install.bat` to skip on WSL2).
- **Linux and macOS**:
  ```bash
  ./install.sh --with-stt   # New install
  ./install-stt.sh          # Add to an existing install
  ```

`install-stt.sh` requires `ffmpeg`, `curl`, and `git`, builds `typhoon-asr` at pinned commit `0974c69` (via Cargo or `rust:1.90-bookworm`), downloads and SHA-256-verifies `typhoon-asr-edge`, writes `STT_BIN` and `STT_MODEL` to `.env`, and restarts the service.

Flags: `--force`, `--yes`, `--skip-restart`, `--uninstall`.

To test, send `/status` in Telegram and check for `Voice STT: on-demand (typhoon-asr: typhoon-asr-edge)`, then send a voice note in an attached topic.

## Pipeline

1. Downloads the Telegram voice/audio file to a temporary directory (deleted afterward).
2. `ffmpeg` converts it to 16 kHz mono WAV and splits it into `STT_CHUNK_SECONDS` chunks (default `25`).
3. Runs `typhoon-asr transcribe --model <STT_MODEL>` once across all chunks (2-minute timeout).
4. Sends the joined transcript through the standard input path (respecting `SAY_PROGRAMS` and `/unlock`).

## Reproducibility check

Both `install-stt.sh` (Linux/macOS/WSL2) and the Docker build verify the upstream checkpoint SHA-256 (`5a66e44bf6467c91ca01898cd166c7c57dc1482f5da66026fc87102fd78aa3b9`). Verify your exported model matches the benchmarked weights:

```bash
# Linux / WSL2 (use `shasum -a 256` on macOS)
sha256sum ~/.local/share/typhoon-asr/models/typhoon-asr-edge/model.safetensors

# Docker
docker exec remote-cli-harness sha256sum /opt/typhoon-asr/models/typhoon-asr-edge/model.safetensors
```

Expected hash: `b8c0092a3bc1a9f900614ca077f8dcd625c1649949f48cfe739498ee91c13306`.
