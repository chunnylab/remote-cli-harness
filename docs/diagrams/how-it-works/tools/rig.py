"""The drawing engine: one story on one page, written as code.

generate.py imports this module, builds a Page and writes the .drawio beside
the folder. Everything a reader sees is authored in generate.py; this file
only provides the Page API, the AWS shape styles and the base64 logo loader.

The API in one glance:

    p = Page("main")
    box = p.v(label, style, x, y, w, h, hint="id", parent="1", container=False)
    p.e(src, tgt, style, label="", pts=[(x, y)], hint="id")

v() takes absolute page coordinates even inside containers; it stores them
relative to the parent, so moving a whole group moves its children and a
cell still moves by changing one number. The hint becomes part of the cell
id, which keeps ids stable across regenerations.
"""
import base64
import os
from html import escape

HERE = os.path.dirname(os.path.abspath(__file__))

FONT = "fontFamily=Helvetica;"
INK, MUTED, LINE = "#232F3E", "#545B64", "#8C959F"


class Page:
    def __init__(self, pid):
        self.pid, self.cells, self.n, self.origin = pid, [], 0, {"1": (0, 0)}

    def v(self, value, style, x, y, w, h, hint="v", parent="1", container=False):
        """x, y are absolute page coordinates; stored relative to the parent."""
        self.n += 1
        cid = f"{self.pid}-{hint}-{self.n}"
        px, py = self.origin[parent]
        if container:
            self.origin[cid] = (x, y)
        self.cells.append(
            f'<mxCell id="{cid}" value="{escape(value, quote=True)}" style="{FONT}{style}" vertex="1" '
            f'parent="{parent}"><mxGeometry x="{x - px}" y="{y - py}" width="{w}" height="{h}" '
            f'as="geometry"/></mxCell>')
        return cid

    def e(self, src, tgt, style, label="", pts=(), hint="e"):
        self.n += 1
        cid = f"{self.pid}-{hint}-{self.n}"
        p = "".join(f'<mxPoint x="{x}" y="{y}"/>' for x, y in pts)
        p = f'<Array as="points">{p}</Array>' if p else ""
        self.cells.append(
            f'<mxCell id="{cid}" value="{escape(label, quote=True)}" style="{FONT}{style}" edge="1" '
            f'parent="1" source="{src}" target="{tgt}"><mxGeometry relative="1" as="geometry">{p}'
            f'</mxGeometry></mxCell>')
        return cid

    def xml(self, name, w, h):
        return (f'<diagram id="{self.pid}" name="{escape(name)}"><mxGraphModel dx="1400" dy="900" grid="1" '
                f'gridSize="10" guides="1" tooltips="1" connect="1" arrows="1" fold="1" page="1" pageScale="1" '
                f'pageWidth="{w}" pageHeight="{h}" background="#FFFFFF" math="0" shadow="0"><root>'
                f'<mxCell id="0"/><mxCell id="1" parent="0"/>{"".join(self.cells)}</root></mxGraphModel></diagram>')


# ---- styles: one icon generation (current AWS flat set), one edge vocabulary
def icon(res, fill, label_pos="bottom"):
    pos = {"bottom": "verticalLabelPosition=bottom;verticalAlign=top;align=center;",
           "top": "verticalLabelPosition=top;verticalAlign=bottom;align=center;"}[label_pos]
    return (f"sketch=0;outlineConnect=0;fontColor={INK};gradientColor=none;fillColor={fill};strokeColor=#ffffff;"
            f"dashed=0;{pos}html=1;fontSize=12;fontStyle=0;aspect=fixed;pointerEvents=1;"
            f"shape=mxgraph.aws4.resourceIcon;resIcon=mxgraph.aws4.{res};")


def part(shape, fill):
    return (f"sketch=0;outlineConnect=0;fontColor={INK};gradientColor=none;fillColor={fill};strokeColor=none;"
            f"dashed=0;verticalLabelPosition=bottom;verticalAlign=top;align=center;html=1;fontSize=12;"
            f"fontStyle=0;aspect=fixed;pointerEvents=1;shape=mxgraph.aws4.{shape};")


def group(gr, stroke, font, fill="none", dashed=0, extra=""):
    return (f"points=[];outlineConnect=0;gradientColor=none;html=1;whiteSpace=wrap;fontSize=12;fontStyle=0;"
            f"container=1;pointerEvents=0;collapsible=0;recursiveResize=0;shape=mxgraph.aws4.group;"
            f"grIcon=mxgraph.aws4.{gr};strokeColor={stroke};fillColor={fill};verticalAlign=top;align=left;"
            f"spacingLeft=30;fontColor={font};dashed={dashed};{extra}")


def logo(name, color, below=False):
    """A brand mark from logos/<name>.svg, recoloured, label to its right, or below it with below=True.

    A product with an icon of its own is drawn as this alone, with no shape around it. Put the
    label below when edges enter from both sides, so no line runs through the lettering."""
    svg = open(os.path.join(HERE, "logos", f"{name}.svg"), encoding="utf-8").read().replace("<path ", f'<path fill="{color}" ')
    b64 = base64.b64encode(svg.encode()).decode()
    pos = ("verticalLabelPosition=bottom;labelPosition=center;verticalAlign=top;align=center;spacingTop=2;" if below
           else "verticalLabelPosition=middle;labelPosition=right;verticalAlign=middle;align=left;spacingLeft=6;")
    return (f"shape=image;{pos}imageAspect=0;aspect=fixed;html=1;fontSize=12;fontColor={INK};"
            f"image=data:image/svg+xml,{b64};")


# draw.io's own library styles, copied verbatim from jgraph/drawio
# src/main/webapp/js/diagramly/sidebar/: Sidebar-DFD.js and Sidebar-ThreatModeling.js.
# Build on them with lib() rather than writing a shape style from scratch.
DFD_PROCESS = "html=1;dashed=0;whiteSpace=wrap;"  # "Activity / Process / Entity"
DFD_STORE = "shape=cylinder;whiteSpace=wrap;html=1;boundedLbl=1;backgroundOutline=1;"  # "Data Store"
DFD_FLOW = "endArrow=classic;html=1;"  # "Directional Connector"
TM_BOUNDARY = ("html=1;fontColor=#FF3333;fontStyle=1;align=left;verticalAlign=top;spacing=0;labelBorderColor=none;"
               "fillColor=none;dashed=1;strokeWidth=2;strokeColor=#FF3333;spacingLeft=4;spacingTop=-3;")  # "Trust Boundary"


def lib(style, **over):
    """A library style with overrides: keys keep their order, an override replaces a key or appends it."""
    pairs = dict(kv.split("=", 1) if "=" in kv else (kv, None) for kv in style.split(";") if kv)
    for k, v in over.items():
        pairs[k.replace("_", "")] = str(v)
    return "".join(f"{k};" if v is None else f"{k}={v};" for k, v in pairs.items())


def mark(page, name, color, x, y, parent="1", size=22):
    """A brand mark with no label, nested in the corner of the box it names (pass the box as parent)."""
    return page.v("", logo(name, color), x, y, size, size, f"m-{name}", parent)


# The hero: the platform the story runs on gets its mark at 60px on the boundary of its own zone,
# its label on a white ground so it breaks the dashed line. A 22px corner mark vanishes at page scale.
HERO = "fontSize=13;fontStyle=0;labelBackgroundColor=#FFFFFF;"

TEXT = f"text;html=1;align=left;verticalAlign=top;whiteSpace=wrap;fontColor={INK};"
BADGE = ("rounded=1;arcSize=20;whiteSpace=wrap;html=1;fillColor=#007CBD;strokeColor=none;fontColor=#FFFFFF;"
         "fontStyle=1;fontSize=15;")
# the two line styles every drawing starts from; a drawing adds its own
# vocabulary on top, one meaning per style, all of them in the legend row
SPINE = (f"edgeStyle=orthogonalEdgeStyle;rounded=0;html=1;endArrow=block;endFill=1;endSize=5;strokeColor={INK};"
         "strokeWidth=3;")
THIN = (f"edgeStyle=orthogonalEdgeStyle;rounded=0;html=1;endArrow=block;endFill=1;endSize=4;strokeColor={LINE};"
        f"strokeWidth=1.5;fontSize=11;fontColor={MUTED};labelBackgroundColor=#FFFFFF;")
