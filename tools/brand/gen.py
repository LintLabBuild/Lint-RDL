#!/usr/bin/env python3
"""Regenerates the app icon (a drawn download arrow into a tray) and the "by Lint" chip
(from assets/brand/logo.png, the company wordmark). Needs Pillow:

    python3 tools/brand/gen.py

Writes assets/brand/icon-*.png + icon.ico, copies the PNGs to internal/brand,
the web UI, and builds the Windows resource files (.syso) that put the icon
into rdl.exe and the setup/tray exe. Replace logo.png with a larger file and re-run for a sharper chip.
"""
import io, os, struct, shutil
from PIL import Image, ImageDraw

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
SIZES = [16, 32, 48, 64, 128, 256]
BG = (20, 22, 31, 255)
ACCENT = (0x2f, 0x6f, 0xd6, 255)

logo = Image.open(os.path.join(ROOT, "assets/brand/logo.png")).convert("RGBA")

def tile(n):
    """The RDL app icon: a white download arrow dropping into a tray, on a
    blue-to-indigo rounded square..
    Original artwork (no third-party logo). Drawn big, then shrunk."""
    S = 1024
    k = S / 32
    grad = Image.new("RGBA", (S, S))
    gp = grad.load()
    c1, c2 = (0x3b, 0x8b, 0xf0), (0x4a, 0x3f, 0xc8)
    for y in range(S):
        for x in range(0, S):
            t = (x + y) / (2 * S - 2)
            gp[x, y] = tuple(int(c1[i] + (c2[i] - c1[i]) * t) for i in range(3)) + (255,)
    mask = Image.new("L", (S, S), 0)
    ImageDraw.Draw(mask).rounded_rectangle([0, 0, S - 1, S - 1], radius=int(7.5 * k), fill=255)
    img = Image.new("RGBA", (S, S), (0, 0, 0, 0))
    img.paste(grad, (0, 0), mask)
    d = ImageDraw.Draw(img)
    W = (255, 255, 255, 255)
    w = int(2.8 * k)
    def seg(x1, y1, x2, y2):
        d.line([x1 * k, y1 * k, x2 * k, y2 * k], fill=W, width=w)
        r = w / 2
        for x, y in ((x1, y1), (x2, y2)):
            d.ellipse([x * k - r, y * k - r, x * k + r, y * k + r], fill=W)
    seg(16, 6.5, 16, 18.5)          # stem
    seg(16, 19, 10.2, 13.2)         # head
    seg(16, 19, 21.8, 13.2)
    seg(8, 21.5, 8, 25.5)           # tray: left wall, floor, right wall
    seg(8, 25.5, 24, 25.5)
    seg(24, 25.5, 24, 21.5)
    return img.resize((n, n), Image.LANCZOS)

def company_chip():
    """The company (Lint) wordmark on a dark chip, for "by Lint" credits."""
    H = 96
    pad = 14
    img = Image.new("RGBA", (logo.width + 2 * pad, H + 2 * pad), (0, 0, 0, 0))
    ImageDraw.Draw(img).rounded_rectangle([0, 0, img.width - 1, img.height - 1], radius=22, fill=BG)
    img.alpha_composite(logo, (pad, pad))
    return img

def png_bytes(im):
    b = io.BytesIO(); im.save(b, "PNG", optimize=True); return b.getvalue()

icons = {n: png_bytes(tile(n)) for n in SIZES}
for n, d in icons.items():
    open(os.path.join(ROOT, f"assets/brand/icon-{n}.png"), "wb").write(d)
    if n in (16, 32, 48, 128):
        shutil.copy(os.path.join(ROOT, f"assets/brand/icon-{n}.png"), os.path.join(ROOT, f"internal/brand/icon-{n}.png"))
shutil.copy(os.path.join(ROOT, "assets/brand/icon-128.png"), os.path.join(ROOT, "internal/webui/static/icon.png"))
company_chip().save(os.path.join(ROOT, "internal/webui/static/lint.png"), optimize=True)

ICO_SIZES = [16, 32, 48, 64, 128, 256]

def ico_entries():
    return [(n, icons[n]) for n in ICO_SIZES]

# icon.ico (PNG-compressed entries, fine on Windows Vista and later)
ents = ico_entries()
hdr = struct.pack("<HHH", 0, 1, len(ents))
off = 6 + 16 * len(ents)
dirs, data = b"", b""
for n, d in ents:
    dirs += struct.pack("<BBBBHHII", n % 256, n % 256, 0, 0, 1, 32, len(d), off + len(data))
    data += d
open(os.path.join(ROOT, "assets/brand/icon.ico"), "wb").write(hdr + dirs + data)

# ---- .syso: a COFF object holding a .rsrc section (RT_ICON + RT_GROUP_ICON)
def align(b, a=4):
    return b + b"\0" * (-len(b) % a)

# Application manifest (RT_MANIFEST): modern-look buttons (common controls 6),
# sharp text on high-DPI screens, runs without administrator rights.
MANIFEST = b"""<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <assemblyIdentity type="win32" name="LintLabBuild.rdl" version="1.0.0.0"/>
  <dependency><dependentAssembly>
    <assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0" processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/>
  </dependentAssembly></dependency>
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3"><security><requestedPrivileges>
    <requestedExecutionLevel level="asInvoker" uiAccess="false"/>
  </requestedPrivileges></security></trustInfo>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1"><application>
    <supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/>
  </application></compatibility>
  <application xmlns="urn:schemas-microsoft-com:asm.v3"><windowsSettings>
    <dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true</dpiAware>
    <longPathAware xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">true</longPathAware>
  </windowsSettings></application>
</assembly>
"""

APP_MANIFEST = MANIFEST.replace(
    b"</dpiAware>",
    b"</dpiAware>\n    <dpiAwareness xmlns=\"http://schemas.microsoft.com/SMI/2016/WindowsSettings\">permonitorv2,permonitor</dpiAwareness>")

def build_rsrc(group_id=1, manifest=MANIFEST):
    # Resource tree: type -> name -> language -> data entry
    leaves = []  # (rva placeholder, bytes)
    # RT_ICON (3): ids 1..n ; RT_GROUP_ICON (14): group_id ; language 0x409
    res = {3: {}, 14: {}, 24: {1: manifest}}
    for i, (n, d) in enumerate(ents, 1):
        res[3][i] = d
    grp = struct.pack("<HHH", 0, 1, len(ents))
    for i, (n, d) in enumerate(ents, 1):
        grp += struct.pack("<BBBBHHIH", n % 256, n % 256, 0, 0, 1, 32, len(d), i)
    res[14][group_id] = grp

    def dir_size(k): return 16 + 8 * k
    types = sorted(res)
    # layout: root | per type dir | per name dir | data entries | data
    off = dir_size(len(types))
    type_off = {}
    for t in types:
        type_off[t] = off; off += dir_size(len(res[t]))
    name_off = {}
    for t in types:
        for nid in sorted(res[t]):
            name_off[(t, nid)] = off; off += dir_size(1)
    de_off = {}
    for t in types:
        for nid in sorted(res[t]):
            de_off[(t, nid)] = off; off += 16
    data_off = {}
    blob = b""
    for t in types:
        for nid in sorted(res[t]):
            data_off[(t, nid)] = len(blob); blob += align(res[t][nid])
    data_start = off
    out = b""
    def dirhdr(k): return struct.pack("<IIHHHH", 0, 0, 0, 0, 0, k)
    out += dirhdr(len(types))
    for t in types:
        out += struct.pack("<II", t, 0x80000000 | type_off[t])
    for t in types:
        out += dirhdr(len(res[t]))
        for nid in sorted(res[t]):
            out += struct.pack("<II", nid, 0x80000000 | name_off[(t, nid)])
    for t in types:
        for nid in sorted(res[t]):
            out += dirhdr(1) + struct.pack("<II", 0x409, de_off[(t, nid)])
    relocs = []
    for t in types:
        for nid in sorted(res[t]):
            relocs.append(len(out))  # offset of the RVA field
            out += struct.pack("<IIII", data_start + data_off[(t, nid)], len(res[t][nid]), 0, 0)
    assert len(out) == data_start
    out += blob
    return out, relocs

def syso(machine, reloc_type, **kw):
    sec, relocs = build_rsrc(**kw)
    nreloc = len(relocs)
    raw_off = 20 + 40
    reloc_off = raw_off + len(sec)
    sym_off = reloc_off + 10 * nreloc
    file = struct.pack("<HHIIIHH", machine, 1, 0, sym_off, 2, 0, 0)  # 2 = symbol + its aux record
    sh = struct.pack("<8sIIIIIIHHI", b".rsrc", 0, 0, len(sec), raw_off, reloc_off, 0, nreloc, 0, 0x40000040)
    rel = b"".join(struct.pack("<IIH", o, 0, reloc_type) for o in relocs)
    sym = struct.pack("<8sIhHBB", b".rsrc", 0, 1, 0, 3, 1)
    aux = struct.pack("<IHHIHBBBB", len(sec), nreloc, 0, 0, 0, 0, 0, 0, 0)[:18]
    return file + sh + sec + rel + sym + aux + struct.pack("<I", 4)

for goarch, machine, rt in (("amd64", 0x8664, 3), ("arm64", 0xAA64, 2)):
    blob = syso(machine, rt)
    for d in ("cmd/rdl", "cmd/rdl-tray"):
        open(os.path.join(ROOT, d, f"rsrc_windows_{goarch}.syso"), "wb").write(blob)
    # The desktop window: Wails looks up its window icon as group id 3, and
    # draws sharp text per monitor.
    app = syso(machine, rt, group_id=3, manifest=APP_MANIFEST)
    open(os.path.join(ROOT, "desktop", f"rsrc_windows_{goarch}.syso"), "wb").write(app)
print("ok")
