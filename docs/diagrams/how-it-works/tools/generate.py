"""How remote-cli-harness works: Telegram as a live console.

Writes ../how-it-works.drawio. Run from anywhere:
    python3 docs/diagrams/how-it-works/tools/generate.py

Form: Visual data-flow overview showing a live Telegram chat streaming a local
Claude Code console as text and forwarding typed replies back into the console.
"""
import os

from rig import (
    DFD_PROCESS,
    INK,
    MUTED,
    SPINE,
    TEXT,
    Page,
    lib,
    mark,
)

HERE = os.path.dirname(os.path.abspath(__file__))
OUT = os.path.join(HERE, "..", "how-it-works.drawio")

TG_BLUE = "#0284C7"
TG_LIGHT = "#F0F9FF"
GO_CYAN = "#00ADD8"
CLAUDE_CORAL = "#D97757"
GOOGLE_BLUE = "#4285F4"
TERM_BG = "#0F172A"
TERM_BAR = "#1E293B"
TERM_TEXT = "#F8FAFC"

STREAM_ARROW = (
    "edgeStyle=orthogonalEdgeStyle;rounded=0;html=1;endArrow=block;endFill=1;endSize=6;"
    f"strokeColor={TG_BLUE};strokeWidth=3;fontSize=12;fontStyle=1;fontColor={TG_BLUE};"
    "labelBackgroundColor=#FFFFFF;"
)

INPUT_ARROW = (
    SPINE + f"endSize=6;fontSize=12;fontStyle=1;fontColor={INK};labelBackgroundColor=#FFFFFF;"
)

PHONE_FRAME = lib(
    DFD_PROCESS,
    rounded=1,
    arcSize=5,
    fillColor=TG_LIGHT,
    strokeColor=TG_BLUE,
    strokeWidth=2,
    fontColor="#FFFFFF",
    fontSize=13,
    fontStyle=1,
    align="left",
    verticalAlign="top",
    spacingTop=10,
    spacingLeft=44,
    container=1,
)

BOT_BUBBLE = lib(
    DFD_PROCESS,
    rounded=1,
    arcSize=6,
    fillColor="#FFFFFF",
    strokeColor="#CBD5E1",
    strokeWidth=1.5,
    fontColor=INK,
    fontSize=12,
    fontFamily="Courier New",
    align="left",
    verticalAlign="top",
    spacingTop=10,
    spacingLeft=12,
    spacingRight=10,
)

BTN_PILL = lib(
    DFD_PROCESS,
    rounded=1,
    arcSize=24,
    fillColor="#E0F2FE",
    strokeColor="#7DD3FC",
    strokeWidth=1,
    fontColor="#0369A1",
    fontSize=11,
    fontStyle=1,
    align="center",
    verticalAlign="middle",
)

USER_BUBBLE = lib(
    DFD_PROCESS,
    rounded=1,
    arcSize=12,
    fillColor="#DCFCE7",
    strokeColor="#86EFAC",
    strokeWidth=1.5,
    fontColor="#14532D",
    fontSize=12,
    align="left",
    verticalAlign="middle",
    spacingLeft=12,
    spacingRight=10,
)

BRIDGE_BOX = lib(
    DFD_PROCESS,
    rounded=1,
    arcSize=8,
    fillColor="#F8FAFC",
    strokeColor="#64748B",
    strokeWidth=2,
    fontColor=INK,
    fontSize=13,
    align="left",
    verticalAlign="middle",
    spacingLeft=50,
    spacingRight=12,
    container=1,
)

TERM_FRAME = lib(
    DFD_PROCESS,
    rounded=1,
    arcSize=5,
    fillColor=TERM_BG,
    strokeColor="#334155",
    strokeWidth=2,
    fontColor=TERM_TEXT,
    fontSize=13,
    fontStyle=1,
    align="left",
    verticalAlign="top",
    spacingTop=10,
    spacingLeft=46,
    container=1,
)

TERM_SCREEN = lib(
    DFD_PROCESS,
    rounded=0,
    fillColor=TERM_BG,
    strokeColor="#334155",
    strokeWidth=1,
    fontColor=TERM_TEXT,
    fontSize=12,
    fontFamily="Courier New",
    align="left",
    verticalAlign="top",
    spacingTop=10,
    spacingLeft=12,
    spacingRight=10,
)

OTHER_TAB = lib(
    DFD_PROCESS,
    rounded=1,
    arcSize=8,
    fillColor="#F8FAFC",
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

p = Page("main")

# Header
p.v(
    "How remote-cli-harness works: Telegram as a live console",
    TEXT + "fontSize=26;fontStyle=1;",
    40, 22, 1360, 38, "title",
)
p.v(
    "Telegram mirrors your local Claude Code or Antigravity CLI screen as plain text, and your replies type straight into the console (2026-12-01).",
    TEXT + f"fontSize=14;fontColor={MUTED};",
    40, 62, 1360, 22, "sub",
)
p.v("", f"line;strokeWidth=1;html=1;strokeColor={INK};", 40, 92, 1360, 8, "rule")

# --- Left: Telegram Chat Mockup ---
tg_phone = p.v(
    "",
    lib(PHONE_FRAME, fillColor=TG_LIGHT),
    40, 130, 410, 505, "tg_phone", container=True,
)
tg_header = p.v(
    "Telegram  ·  Topic: claude-api",
    lib(DFD_PROCESS, rounded=0, fillColor=TG_BLUE, strokeColor="none", fontColor="#FFFFFF",
        fontSize=13, fontStyle=1, align="left", verticalAlign="middle", spacingLeft=44, container=1),
    40, 130, 410, 42, "tg_hdr", tg_phone, container=True,
)
mark(p, "telegram", "#FFFFFF", 52, 140, tg_header, size=22)

stream_bubble = p.v(
    "<b>▶ Attached: claude-api</b><br>"
    "<font color='#545B64'>Type directly here to send input.</font><br><br>"
    "❯ Fix the auth middleware timeout<br>"
    "● Read(internal/auth/middleware.go)<br>"
    "● Edit(internal/auth/middleware.go)<br>"
    "  Updated context timeout to 10s.<br>"
    "❯ Ready for next instruction",
    BOT_BUBBLE,
    58, 188, 374, 212, "stream_bubble", tg_phone,
)

# Inline quick-action buttons under the streamed message
for idx, label in enumerate(["Enter", "y", "Esc", "Ctrl+C"]):
    p.v(label, BTN_PILL, 58 + idx * 95, 410, 88, 28, f"btn_r1_{idx}", tg_phone)
p.v("Detach", BTN_PILL, 58, 446, 183, 28, "btn_detach", tg_phone)
p.v("Close &amp; Clear", BTN_PILL, 249, 446, 183, 28, "btn_close", tg_phone)

user_bubble = p.v(
    "<b>You:</b>  Run go test -race ./...<br>"
    "<font color='#166534'>Plain reply in Telegram (no /send needed)</font>",
    USER_BUBBLE,
    98, 506, 334, 66, "user_bubble", tg_phone,
)

p.v(
    "1 Topic = 1 Session (open up to 5 tabs in parallel)",
    TEXT + f"fontSize=11;fontColor={MUTED};align=center;",
    58, 594, 374, 20, "tg_note", tg_phone,
)

# --- Center: remote-cli-harness Go Bridge ---
bridge = p.v(
    "<b>remote-cli-harness</b><br>"
    "<font color='#545B64'>Standalone Go binary<br>"
    "Outbound HTTPS poll (30s)<br>"
    "Allowlist + TOTP MFA guard</font>",
    BRIDGE_BOX,
    592, 316, 256, 114, "bridge", container=True,
)
mark(p, "go", GO_CYAN, 606, 360, bridge, size=28)

# --- Right: Local Console (tmux + Claude Code) ---
term = p.v(
    "",
    TERM_FRAME,
    980, 130, 420, 384, "term", container=True,
)
term_bar = p.v(
    "tmux: claude-api  (Claude Code CLI)",
    lib(DFD_PROCESS, rounded=0, fillColor=TERM_BAR, strokeColor="none", fontColor=TERM_TEXT,
        fontSize=13, fontStyle=1, align="left", verticalAlign="middle", spacingLeft=44, container=1),
    980, 130, 420, 42, "term_bar", term, container=True,
)
mark(p, "claudecode", CLAUDE_CORAL, 992, 139, term_bar, size=24)

term_screen = p.v(
    "<font color='#94A3B8'>╭─ Claude Code · ~/projects/api ─╮</font><br>"
    "<font color='#94A3B8'>╰────────────────────────────────╯</font><br>"
    "❯ Fix the auth middleware timeout<br>"
    "<font color='#38BDF8'>● Read</font>(internal/auth/middleware.go)<br>"
    "<font color='#4ADE80'>● Edit</font>(internal/auth/middleware.go)<br>"
    "  Updated context timeout to 10s.<br><br>"
    "<font color='#FDE047'>❯ Run go test -race ./...  █</font><br>"
    "<font color='#94A3B8'>(received via tmux send-keys -l + Enter)</font>",
    TERM_SCREEN,
    996, 184, 388, 314, "term_screen", term,
)

# Secondary parallel tab card below the primary console
other_tab = p.v(
    "<b>Parallel tabs (up to 5 sessions)</b><br>"
    "<font color='#545B64'>Topic B -> tmux: agy-web (Antigravity CLI)<br>"
    "Shells (bash/zsh) require 6-digit TOTP /unlock</font>",
    OTHER_TAB,
    980, 540, 420, 95, "other_tab", container=True,
)
mark(p, "google", GOOGLE_BLUE, 994, 575, other_tab, size=24)

# --- Two Clear Bidirectional Flow Paths ---
# Path 1 (Top): Console screen -> Bridge -> Telegram live message
p.e(
    term_screen, bridge,
    STREAM_ARROW + "exitX=0;exitY=0.25;entryX=0.5;entryY=0;",
    label="1. capture-pane (2s-10s)",
    pts=[(720, 262)],
    hint="stream_in",
)
p.e(
    bridge, stream_bubble,
    STREAM_ARROW + "exitX=0;exitY=0.25;entryX=1;entryY=0.5;",
    label="editMessageText",
    pts=[(522, 344), (522, 294)],
    hint="stream_out",
)

# Path 2 (Bottom): Telegram reply -> Bridge -> Console input
p.e(
    user_bubble, bridge,
    INPUT_ARROW + "exitX=1;exitY=0.5;entryX=0.5;entryY=1;",
    label="2. Your reply in Telegram",
    pts=[(720, 539)],
    hint="input_in",
)
p.e(
    bridge, term_screen,
    INPUT_ARROW + "exitX=1;exitY=0.75;entryX=0;entryY=0.82;",
    label="send-keys -l + Enter",
    pts=[(916, 402), (916, 442)],
    hint="input_out",
)

# Legend row
legend = [
    (f"strokeColor={TG_BLUE};strokeWidth=3;", "Live console text streamed to Telegram (capture-pane -> editMessageText)"),
    (f"strokeColor={INK};strokeWidth=3;", "Your Telegram message typed straight into the CLI (send-keys -l + Enter)"),
]
for i, (lstyle, ltext) in enumerate(legend):
    lx = 120 + 620 * i
    p.v("", f"line;html=1;{lstyle}", lx, 672, 42, 8, f"lg_line_{i}")
    p.v(ltext, TEXT + f"fontSize=12;fontColor={MUTED};", lx + 52, 666, 540, 22, f"lg_txt_{i}")

out = (
    '<mxfile host="app.diagrams.net" agent="how-it-works generator" version="31.4.5">'
    + p.xml("How remote-cli-harness works: Telegram as a live console", 1440, 715)
    + "</mxfile>"
)
with open(OUT, "w", encoding="utf-8", newline="\n") as f:
    f.write(out)
print("ok", len(out))
