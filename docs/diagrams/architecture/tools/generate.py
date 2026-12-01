"""remote-cli-harness: Telegram to local tmux CLI harnesses.

Writes ../architecture.drawio. Run from anywhere:
    python3 docs/diagrams/architecture/tools/generate.py

Form: Container and trust-boundary data-flow diagram (left to right = depth of
trust, from Telegram client outside to local tmux panes inside the host).
"""
import os

from rig import (
    DFD_PROCESS,
    INK,
    LINE,
    MUTED,
    SPINE,
    TEXT,
    THIN,
    TM_BOUNDARY,
    Page,
    lib,
    logo,
    mark,
    part,
)

HERE = os.path.dirname(os.path.abspath(__file__))
OUT = os.path.join(HERE, "..", "architecture.drawio")

# Line vocabulary: one style per trust/traffic class, all shown in the legend.
MFA_COLOR = "#B45309"
MFA_LINE = (
    "edgeStyle=orthogonalEdgeStyle;rounded=0;html=1;endArrow=block;endFill=1;endSize=5;"
    f"strokeColor={MFA_COLOR};strokeWidth=2;dashed=1;dashPattern=6 4;"
    f"fontSize=11;fontColor={MFA_COLOR};labelBackgroundColor=#FFFFFF;"
)

TG_BLUE = "#26A5E4"
GO_CYAN = "#00ADD8"
CLAUDE_CORAL = "#D97757"
GOOGLE_BLUE = "#4285F4"
BOUNDARY_TEXT = "#C7362B"  # 5.3:1 on white (TM_BOUNDARY #FF3333 is 3.6:1)

CARD_STYLE = lib(
    DFD_PROCESS,
    rounded=1,
    arcSize=8,
    fillColor="#FFFFFF",
    strokeColor="#CBD5E1",
    strokeWidth=1.5,
    fontColor=INK,
    fontSize=12,
    align="left",
    verticalAlign="middle",
    spacingLeft=12,
    spacingRight=10,
)

SESSION_CARD = lib(
    DFD_PROCESS,
    rounded=1,
    arcSize=8,
    fillColor="#FFFFFF",
    strokeColor="#CBD5E1",
    strokeWidth=1.5,
    fontColor=INK,
    fontSize=12,
    align="left",
    verticalAlign="middle",
    spacingLeft=46,
    spacingRight=10,
    container=1,
)

SHELL_CARD = lib(
    SESSION_CARD,
    strokeColor=MFA_COLOR,
    dashed=1,
    dashPattern="6 4",
    fillColor="#FFFBEB",
)

GROUP_BOX = lib(
    DFD_PROCESS,
    rounded=1,
    arcSize=4,
    fillColor="#F8FAFC",
    strokeColor="#94A3B8",
    strokeWidth=1.5,
    fontColor=INK,
    fontSize=13,
    fontStyle=1,
    align="left",
    verticalAlign="top",
    spacingTop=10,
    spacingLeft=14,
    container=1,
)

TG_GROUP = lib(
    GROUP_BOX,
    fillColor="#F0F9FF",
    strokeColor=TG_BLUE,
    spacingLeft=44,
)

HOST_BOUNDARY = lib(
    TM_BOUNDARY,
    fontColor=BOUNDARY_TEXT,
    fontSize=13,
    spacingLeft=12,
    spacingTop=8,
    container=1,
)

p = Page("main")

# Header: title, standfirst with verification date, horizontal rule.
p.v(
    "remote-cli-harness: Telegram to local tmux CLI harnesses",
    TEXT + "fontSize=26;fontStyle=1;",
    40, 22, 1380, 38, "title",
)
p.v(
    "Multi-session Telegram topics, outbound HTTPS long-polling, allowlist routing, and TOTP MFA gating (checked 2026-12-01).",
    TEXT + f"fontSize=14;fontColor={MUTED};",
    40, 62, 1380, 22, "sub",
)
p.v("", f"line;strokeWidth=1;html=1;strokeColor={INK};", 40, 92, 1400, 8, "rule")

# --- External Zone: Operator and Telegram Forum / Chat ---
user = p.v(
    "Operator<br><font color='#545B64'>Phone or Desktop</font>",
    part("user", INK),
    44, 345, 48, 48, "operator",
)

tg_frame = p.v(
    "Telegram (1 Topic = 1 Session)",
    TG_GROUP,
    148, 140, 252, 480, "tg_client", container=True,
)
mark(p, "telegram", TG_BLUE, 160, 148, tg_frame, size=22)

topic_a = p.v(
    "<b>Topic A: claude-api</b><br><font color='#545B64'>Live screen + direct typing<br>Quick keys: Enter, y, Esc, C-c</font>",
    CARD_STYLE,
    166, 196, 216, 94, "topic_a", tg_frame,
)
topic_b = p.v(
    "<b>Topic B: agy-web</b><br><font color='#545B64'>Live screen + direct typing<br>Independent stream &amp; /detach</font>",
    CARD_STYLE,
    166, 332, 216, 94, "topic_b", tg_frame,
)
main_chat = p.v(
    "<b>Main Chat / Cards</b><br><font color='#545B64'>/sessions card, /attach, /active<br>/peek, /unlock &lt;6-digit TOTP&gt;</font>",
    CARD_STYLE,
    166, 468, 216, 94, "main_chat", tg_frame,
)

# Telegram Cloud API icon (no box around a product with its own mark).
tg_api = p.v(
    "<b>Telegram Bot API</b><br><font color='#545B64'>HTTPS cloud relay<br>Bot menu + callbacks</font>",
    logo("telegram", TG_BLUE, below=True),
    468, 353, 52, 52, "tg_api",
)

# --- Host Trust Boundary ---
host = p.v(
    "Trust Boundary: Local Linux Host (outbound HTTPS only; zero inbound ports)",
    HOST_BOUNDARY,
    604, 126, 836, 514, "host_boundary", container=True,
)

# Go daemon container
daemon = p.v(
    "remote-cli-harness (Go stdlib)",
    lib(GROUP_BOX, spacingLeft=44),
    624, 168, 276, 444, "daemon", host, container=True,
)
mark(p, "go", GO_CYAN, 636, 176, daemon, size=24)

allowlist = p.v(
    "<b>1. Chat ID Allowlist</b><br><font color='#545B64'>TELEGRAM_ALLOWED_CHAT_IDS<br>Drops unauthorized messages</font>",
    CARD_STYLE,
    642, 218, 240, 86, "allowlist", daemon,
)
router = p.v(
    "<b>2. Multi-Session Router</b><br><font color='#545B64'>Up to 5 concurrent streams<br>2s-10s edit pace, 429 backoff</font>",
    CARD_STYLE,
    642, 344, 240, 92, "router", daemon,
)
mfa_gate = p.v(
    "<b>3. Harness &amp; MFA Gate</b><br><font color='#545B64'>SAY_PROGRAMS: claude, agy<br>Other panes: TOTP /unlock (10m)</font>",
    CARD_STYLE,
    642, 476, 240, 102, "mfa_gate", daemon,
)

# Local tmux Server container
tmux_box = p.v(
    "Local tmux Server (exact match: has-session -t =&lt;name&gt;)",
    lib(GROUP_BOX, spacingLeft=44),
    992, 168, 428, 444, "tmux_server", host, container=True,
)
mark(p, "terminal", INK, 1004, 176, tmux_box, size=22)

sess_claude = p.v(
    "<b>Session: claude-api</b> (allowlisted)<br><font color='#545B64'>Claude Code CLI · Bound to Topic A<br>capture-pane &amp; send-keys -l</font>",
    SESSION_CARD,
    1014, 218, 384, 92, "sess_claude", tmux_box, container=True,
)
mark(p, "claudecode", CLAUDE_CORAL, 1028, 250, sess_claude, size=26)

sess_agy = p.v(
    "<b>Session: agy-web</b> (allowlisted)<br><font color='#545B64'>Antigravity CLI (agy) · Bound to Topic B<br>capture-pane &amp; send-keys -l</font>",
    SESSION_CARD,
    1014, 344, 384, 92, "sess_agy", tmux_box, container=True,
)
mark(p, "google", GOOGLE_BLUE, 1028, 376, sess_agy, size=26)

sess_shell = p.v(
    "<b>Session: ops-shell</b> (MFA-gated)<br><font color='#545B64'>Plain bash / zsh · Refused by default<br>Allowed after 6-digit TOTP /unlock</font>",
    SHELL_CARD,
    1014, 476, 384, 102, "sess_shell", tmux_box, container=True,
)
mark(p, "terminal", MFA_COLOR, 1028, 513, sess_shell, size=24)

# --- Edges ---
# Operator -> Telegram topics and main chat
p.e(user, topic_a, SPINE + "exitX=1;exitY=0.25;entryX=0;entryY=0.5;", hint="u_a")
p.e(user, topic_b, SPINE + "exitX=1;exitY=0.5;entryX=0;entryY=0.5;", hint="u_b")
p.e(user, main_chat, THIN + "exitX=1;exitY=0.75;entryX=0;entryY=0.5;", hint="u_m")

# Telegram topics -> Telegram Bot API
p.e(topic_a, tg_api, SPINE + "exitX=1;exitY=0.5;entryX=0;entryY=0.25;", pts=[(416, 243), (416, 366)], hint="a_api")
p.e(topic_b, tg_api, SPINE + "exitX=1;exitY=0.5;entryX=0;entryY=0.5;", hint="b_api")
p.e(main_chat, tg_api, THIN + "exitX=1;exitY=0.5;entryX=0;entryY=0.75;", pts=[(416, 515), (416, 392)], hint="m_api")

# Daemon -> Telegram Bot API (outbound HTTPS long-polling opened from inside host)
p.e(
    allowlist, tg_api,
    SPINE + f"exitX=0;exitY=0.5;entryX=1;entryY=0.5;fontSize=11;fontColor={INK};labelBackgroundColor=#FFFFFF;",
    label="outbound 30s poll",
    pts=[(558, 261), (558, 379)],
    hint="poll",
)

# Internal daemon flow
p.e(allowlist, router, SPINE + "exitX=0.5;exitY=1;entryX=0.5;entryY=0;", hint="a_r")
p.e(router, mfa_gate, SPINE + "exitX=0.5;exitY=1;entryX=0.5;entryY=0;", hint="r_g")

# Daemon -> tmux sessions
p.e(
    router, sess_claude,
    SPINE + f"exitX=1;exitY=0.25;entryX=0;entryY=0.5;fontSize=11;fontColor={INK};labelBackgroundColor=#FFFFFF;",
    label="direct",
    pts=[(946, 367), (946, 264)],
    hint="r_claude",
)
p.e(
    router, sess_agy,
    SPINE + f"exitX=1;exitY=0.55;entryX=0;entryY=0.5;fontSize=11;fontColor={INK};labelBackgroundColor=#FFFFFF;",
    label="direct",
    pts=[(946, 395), (946, 390)],
    hint="r_agy",
)
p.e(
    mfa_gate, sess_shell,
    MFA_LINE + "exitX=1;exitY=0.5;entryX=0;entryY=0.5;",
    label="TOTP /unlock",
    hint="g_shell",
)

# --- Legend row ---
legend_items = [
    (f"strokeColor={INK};strokeWidth=3;", "Authorized control and live stream"),
    (f"strokeColor={MFA_COLOR};strokeWidth=2;dashed=1;dashPattern=6 4;", "MFA-gated shell input (/unlock)"),
    (f"strokeColor={LINE};strokeWidth=1.5;", "Cards, /sessions, and /peek reads"),
    ("strokeColor=#FF3333;strokeWidth=2;dashed=1;", "Host trust boundary"),
]
for i, (lstyle, ltext) in enumerate(legend_items):
    lx = 60 + 340 * i
    p.v("", f"line;html=1;{lstyle}", lx, 684, 38, 8, f"lg_line_{i}")
    p.v(ltext, TEXT + f"fontSize=12;fontColor={MUTED};", lx + 46, 678, 280, 22, f"lg_txt_{i}")

out = (
    '<mxfile host="app.diagrams.net" agent="architecture generator" version="31.4.5">'
    + p.xml("remote-cli-harness: Telegram to local tmux CLI harnesses", 1480, 730)
    + "</mxfile>"
)
with open(OUT, "w", encoding="utf-8", newline="\n") as f:
    f.write(out)
print("ok", len(out))
