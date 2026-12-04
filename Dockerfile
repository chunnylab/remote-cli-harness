FROM golang:1.24-bookworm AS go-builder
WORKDIR /src
COPY go.mod ./
COPY *.go ./
COPY internal/ ./internal/
RUN CGO_ENABLED=0 go build -o /out/remote-cli-harness .

FROM rust:1.90-bookworm AS stt-builder
# Pinned so the engine matches the one measured in README.md (Voice STT plugin).
ARG TYPHOON_ASR_COMMIT=0974c697eea4070981d3eb13adced1e06113a1d3
RUN git init -q /src \
    && git -C /src fetch -q --depth 1 https://github.com/pongib/typhoon-asr-inference "$TYPHOON_ASR_COMMIT" \
    && git -C /src checkout -q --detach FETCH_HEAD
WORKDIR /src/engine
RUN cargo build --release --bin typhoon-asr \
    && mkdir -p /out \
    && cp target/release/typhoon-asr /out/typhoon-asr

FROM python:3.12-slim AS stt-exporter
RUN pip install --no-cache-dir --index-url https://download.pytorch.org/whl/cpu torch \
    && pip install --no-cache-dir numpy safetensors sentencepiece pyyaml
COPY --from=stt-builder /src/engine/tools/export_weights.py /tmp/export_weights.py
COPY --from=stt-builder /src/models/typhoon-asr-edge /out/typhoon-asr-edge
# Upstream's keyword verifiers are fitted to this exact checkpoint, hence the checksum.
ADD --checksum=sha256:5a66e44bf6467c91ca01898cd166c7c57dc1482f5da66026fc87102fd78aa3b9 \
    https://huggingface.co/typhoon-ai/typhoon-asr-edge/resolve/main/typhoon_asr_edge.nemo /tmp/typhoon_asr_edge.nemo
RUN python3 /tmp/export_weights.py /tmp/typhoon_asr_edge.nemo /out/typhoon-asr-edge \
    && rm -f /tmp/typhoon_asr_edge.nemo /tmp/export_weights.py

FROM debian:bookworm-slim AS runtime
# Extra Debian packages for the agents that will run inside the container, for example "git curl nodejs npm".
ARG AGENT_PACKAGES=""
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates tmux ffmpeg nano ${AGENT_PACKAGES} \
    && rm -rf /var/lib/apt/lists/*
COPY --from=go-builder /out/remote-cli-harness /usr/local/bin/remote-cli-harness
COPY --from=stt-builder /out/typhoon-asr /usr/local/bin/typhoon-asr
COPY --from=stt-exporter /out/typhoon-asr-edge /opt/typhoon-asr/models/typhoon-asr-edge
COPY .env.example /etc/remote-cli-harness/.env.example
COPY docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh
RUN chmod +x /usr/local/bin/docker-entrypoint.sh \
    && useradd -m -u 1000 -s /bin/bash harness \
    && mkdir -p /home/harness/.config/remote-cli-harness /workspace \
    && chown -R harness:harness /home/harness /workspace

USER harness
WORKDIR /workspace
ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
