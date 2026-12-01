"""Validate a .drawio file: structure, rendered geometry, and a 2x PNG to look at.

Usage: python lint.py ../<name>.drawio
Writes lint/<name>.flat.drawio(.svg) here and <name>.png beside the source.
Exits 0 only when all three stages are clean. Setup is in README.md.
"""
import os, re, shutil, subprocess, sys
import xml.etree.ElementTree as ET

# The Windows console defaults to cp1252 and cannot print the findings.
sys.stdout.reconfigure(encoding="utf-8", errors="replace")

HERE = os.path.dirname(os.path.abspath(__file__))
VALIDATE = os.path.join(HERE, "vendor", "drawio-skill", "skills", "drawio-skill", "scripts", "validate.py")
SUNWOOD = os.path.join(HERE, "vendor", "draw-io-skill", "scripts", "check-drawio-svg-overlaps.mjs")


def find_drawio():
    """The draw.io desktop CLI: $DRAWIO, then PATH, then where installers put it."""
    candidates = [os.environ.get("DRAWIO"), shutil.which("drawio"), shutil.which("draw.io")]
    if sys.platform == "win32":
        for base in (os.environ.get("ProgramFiles"), os.environ.get("LOCALAPPDATA") and
                     os.path.join(os.environ["LOCALAPPDATA"], "Programs")):
            if base:
                candidates.append(os.path.join(base, "draw.io", "draw.io.exe"))
    elif sys.platform == "darwin":
        candidates.append("/Applications/draw.io.app/Contents/MacOS/draw.io")
    for c in candidates:
        if c and os.path.exists(c):
            return c
    sys.exit("draw.io desktop not found. Install it, or set DRAWIO to its executable.")


def run(cmd):
    return subprocess.run(cmd, capture_output=True, text=True, encoding="utf-8", errors="replace")


def flatten(src, dst):
    """Absolute coordinates, parent=1, AWS group frames as plain rectangles.

    The SVG linter reads geometry as page coordinates and reads aws4 group
    frames as edges; both produce findings that are not in the picture.
    """
    tree = ET.parse(src)
    for model in tree.iter("mxGraphModel"):
        cells = {c.get("id"): c for c in model.iter("mxCell")}
        def origin(cid):
            c = cells.get(cid)
            if c is None or c.get("vertex") != "1":
                return (0.0, 0.0)
            g = c.find("mxGeometry")
            ox, oy = origin(c.get("parent"))
            return (ox + float(g.get("x", 0)), oy + float(g.get("y", 0)))
        shifts = {cid: origin(c.get("parent")) for cid, c in cells.items() if c.get("vertex") == "1"}
        for cid, c in cells.items():
            if c.get("vertex") != "1":
                continue
            g = c.find("mxGeometry")
            dx, dy = shifts[cid]
            g.set("x", str(float(g.get("x", 0)) + dx)); g.set("y", str(float(g.get("y", 0)) + dy))
            c.set("parent", "1")
            st = c.get("style", "")
            if "shape=mxgraph.aws4.group" in st:
                st = re.sub(r"shape=mxgraph\.aws4\.group;", "rounded=0;", st)
                st = re.sub(r"grIcon=[^;]*;", "", st)
            c.set("style", st.replace("container=1;", ""))
    tree.write(dst, encoding="utf-8")


def triage(path, out):
    """Drop Sunwood findings that the source file proves are not defects.

    Each rule is narrow and printed with its count, so nothing disappears
    silently. Anything not matched by a rule stays an issue.
    """
    tree = ET.parse(path)
    cells = {c.get("id"): c for c in tree.iter("mxCell")}
    def style(cid):
        return cells[cid].get("style", "") if cid in cells else ""
    def outside_label(cid):
        st = style(cid)
        return ("verticalLabelPosition=bottom" in st or "verticalLabelPosition=top" in st
                or "labelPosition=right" in st)
    def ancestors(cid):
        c = cells.get(cid)
        while c is not None and c.get("parent") not in (None, "0", "1"):
            yield c.get("parent")
            c = cells.get(c.get("parent"))
    kept, dropped = [], {}
    def drop(why):
        dropped[why] = dropped.get(why, 0) + 1
    for line in out.strip().splitlines():
        m = re.match(r"- ([\w()-]+): (\S+)(?: (?:<->|->|overlaps|crosses label text in) (\S+))?", line)
        if not m:
            kept.append(line); continue
        kind, a, b = m.groups()
        if kind in ("text-contrast",) or kind.startswith("text-overflow"):
            if outside_label(a):
                drop("label sits outside its icon, so icon fill and icon box do not apply"); continue
        if kind == "text-overflow(width)" and "whiteSpace=wrap" in style(a):
            drop("text wraps; width overflow was measured as one line"); continue
        if kind == "edge-rect":
            e = cells.get(a)
            ends = {e.get("source"), e.get("target")} if e is not None else set()
            if any(b in ancestors(x) for x in ends if x):
                drop("edge enters a container to reach a cell inside it"); continue
        if kind == "edge-edge" and "collinear" in line:
            ea, eb = cells.get(a), cells.get(b)
            if ea is not None and eb is not None and ea.get("source") == eb.get("source"):
                drop("fan-out from one source shares its trunk by design"); continue
        if kind == "edge-terminal" and cells.get(a) is not None and cells[a].get("vertex") == "1" \
                and re.search(r"shape=cylinder3?;", style(a)):
            drop("a data store's cylinder is drawn as a path, not a connector"); continue
        if kind == "edge-label" and style(a).startswith("fontFamily=Helvetica;line;"):
            drop("rule line under the title is a shape, not a connector"); continue
        kept.append(re.sub(r" \[[^\]\n]{50,}\]", " […]", line))
    return kept, dropped


def main(path):
    name = os.path.splitext(os.path.basename(path))[0]
    drawio = find_drawio()
    os.makedirs(os.path.join(HERE, "lint"), exist_ok=True)
    flat = os.path.join(HERE, "lint", name + ".flat.drawio")
    flatten(path, flat)
    print("== 1. structure (validate.py --strict)")
    r1 = run([sys.executable, VALIDATE, "--strict", "--score", path])
    print((r1.stdout + r1.stderr).strip())
    print("== 2. rendered geometry (draw.io desktop SVG + Sunwood linter)")
    run([drawio, "-x", "-f", "svg", "-o", flat + ".svg", flat])
    r2 = run(["node", SUNWOOD, flat + ".svg"])
    kept, dropped = triage(path, r2.stdout + r2.stderr)
    print("\n".join(kept))
    for why, n in dropped.items():
        print(f"   ignored {n}: {why}")
    issues = [k for k in kept if k.startswith("- ")]
    print(f"   {len(issues)} issue(s) left")
    print("== 3. PNG for the eye")
    png = os.path.join(os.path.dirname(os.path.abspath(path)), name + ".png")
    run([drawio, "-x", "-f", "png", "-s", "2", "-b", "32", "-o", png, path])
    print(png)
    sys.exit(1 if (r1.returncode or issues) else 0)


main(sys.argv[1] if len(sys.argv) > 1 else sys.exit("usage: python lint.py <drawing>.drawio"))
