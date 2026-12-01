# Generator and lint pipeline

`generate.py` writes `../how-it-works.drawio`. `lint.py` checks a `.drawio`
file in three stages and exits 0 only when all three are clean:

1. `validate.py --strict` from Agents365-ai/drawio-skill: XML structure, ids,
   sibling overlaps, straight-line crossings.
2. The Sunwood-ai-labs/draw-io-skill SVG linter, run on an SVG that draw.io
   desktop exports: crossings, label collisions, text overflow, contrast.
3. A 2x PNG beside the source, for a person to look at.

Stage 2 reads a flattened copy of the file. The linter treats coordinates as
page coordinates and AWS group frames as connectors, so the copy puts every
cell on the page and turns each group frame into a plain rectangle. The file
you edit keeps its nesting.

Findings that the source file proves are not defects are dropped by named
rules in `triage()`, and each run prints how many each rule dropped. A
finding that no rule matches stays an issue.

## Setup

Needs Python 3.9 or later, Node 20 or later, git, and draw.io desktop.
The two linters are cloned into `vendor/`, which is not committed, at the
commits this pipeline was checked against.

Windows, in PowerShell from this folder:

```powershell
winget install JGraph.Draw
git clone https://github.com/Agents365-ai/drawio-skill vendor/drawio-skill
git -C vendor/drawio-skill checkout 7aa92f73819766eb914fffac66762cf2adb5d828
git clone https://github.com/Sunwood-ai-labs/draw-io-skill vendor/draw-io-skill
git -C vendor/draw-io-skill checkout 131921b2039b02fc8ee16b23bdb951b1fbb59594
npm ci --prefix vendor/draw-io-skill
```

macOS: `brew install --cask drawio`, then the same five git and npm lines.

Linux, checked on Ubuntu 26.04: draw.io desktop installs without sudo.
Download the `amd64` `.deb` from
https://github.com/jgraph/drawio-desktop/releases, unpack it in the home
directory, and wrap the binary with `xvfb-run`:

```bash
mkdir -p ~/.local/opt/drawio-pkg ~/.local/bin
dpkg -x drawio-amd64-*.deb ~/.local/opt/drawio-pkg
printf '#!/bin/sh\nexec xvfb-run -a %s/.local/opt/drawio-pkg/opt/drawio/drawio --no-sandbox --disable-gpu "$@"\n' "$HOME" > ~/.local/bin/drawio-headless
chmod +x ~/.local/bin/drawio-headless
export DRAWIO=~/.local/bin/drawio-headless   # add this line to ~/.bashrc
```

Every shared library resolved against a stock Ubuntu 26.04, so the unpacked
binary ran as-is. `xvfb-run` comes from the `xvfb` package, which does need
`sudo apt install xvfb`. Then the same five git and npm lines as above.

WSL2 on Windows differs in two places. The unpacked binary misses
`libnss3`, `libnspr4` and `libasound2`, and `xvfb` is not needed because
WSLg already provides a display at `:0`. Without sudo, unpack the three
packages the same way as draw.io and point the wrapper at them:

```bash
mkdir -p ~/.local/opt/playwright-libs && cd "$(mktemp -d)"
apt-get download libnss3 libnspr4 libasound2t64
for f in *.deb; do dpkg -x "$f" ~/.local/opt/playwright-libs; done
cat > ~/.local/bin/drawio-headless <<'EOF'
#!/bin/sh
export LD_LIBRARY_PATH="$HOME/.local/opt/playwright-libs/usr/lib/x86_64-linux-gnu${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"
BIN="$HOME/.local/opt/drawio-pkg/opt/drawio/drawio"
command -v xvfb-run >/dev/null 2>&1 && exec xvfb-run -a "$BIN" --no-sandbox --disable-gpu "$@"
export DISPLAY="${DISPLAY:-:0}"
exec "$BIN" --no-sandbox --disable-gpu "$@"
EOF
chmod +x ~/.local/bin/drawio-headless
```

With sudo, `sudo apt install libnss3 libnspr4 libasound2t64` does the same
and the wrapper needs no `LD_LIBRARY_PATH`.

The drawing names Helvetica, which Ubuntu does not ship. Without a font of
the same metrics, fontconfig falls back to DejaVu Sans, which is wider: the
linter still passes, but in the PNG a long title wraps onto the subtitle.
Liberation Sans has Helvetica's metrics and needs no sudo:

```bash
cd "$(mktemp -d)" && apt-get download fonts-liberation && dpkg -x fonts-liberation_*.deb x
mkdir -p ~/.local/share/fonts && cp x/usr/share/fonts/truetype/liberation/LiberationSans-*.ttf ~/.local/share/fonts/
fc-cache -f ~/.local/share/fonts && fc-match Helvetica   # should print Liberation Sans
```

`lint.py` finds draw.io through `$DRAWIO`, then `PATH`, then the default
install folder (`%ProgramFiles%\draw.io` or `%LOCALAPPDATA%\Programs\draw.io`
on Windows, `/Applications` on macOS). Set `DRAWIO` if it is elsewhere.

## Use

```
python generate.py
python lint.py ../how-it-works.drawio
```

Edits made by hand in draw.io are lost the next time `generate.py` runs.
Pick one: edit the drawing in draw.io and stop running the generator, or edit
`generate.py` and regenerate.

`lint.py` rewrites the PNG beside the source on every run, and the bytes
differ between platforms and draw.io versions even when the picture does
not. When only the export was rerun, restore the PNG with `git checkout`;
keep a changed PNG only when the drawing itself changed.

## The draw.io MCP server

`claude mcp add drawio -- npx -y drawio-mcp-server --editor` serves draw.io
at http://localhost:3000/ for the MCP tools. It does not need draw.io
desktop; `lint.py` stage 2 still does. If it fails with CONNECTION_CLOSED,
a stale instance is usually holding its WebSocket port 3333:

```bash
ss -tlnp | grep 3333          # Linux
lsof -nP -iTCP:3333 -sTCP:LISTEN   # macOS
```

The pid may belong to another Claude session that is still open; ask
before stopping it, then reconnect with `/mcp`. The server's
`get-shape-by-name` reads draw.io's own libraries, so it has no shape draw.io
lacks: draw.io 31.5.2 has no Cloudflare library.

The marks in `logos/` are from simple-icons 16.32.0, CC0-1.0, except three:
`claudecode.svg`, `codex.svg` and `openclaw.svg` are from `@lobehub/icons-static-svg`
1.95.1, MIT, with the root `<svg>` tag reduced to the simple-icons form.
`terminal.svg` was drawn for the studio-baton folder this rig came from.
The `cf-*.svg` marks are Cloudflare's product icons from
`cloudflare/cloudflare-docs` `src/icons/` at commit `0ac6439`, CC-BY-4.0,
unchanged.
