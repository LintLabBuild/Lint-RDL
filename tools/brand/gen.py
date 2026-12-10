#!/usr/bin/env python3
"""Regenerates every logo asset from assets/brand/logo.png (needs Pillow):

    python3 tools/brand/gen.py

Writes assets/brand/icon-*.png + icon.ico, copies the PNGs to internal/brand,
the web UI, and builds the Windows resource files (.syso) that put the icon
into rdl.exe and the setup/tray exe. Replace logo.png with a larger or SVG-
rendered file and re-run to get sharper icons.
"""
import io, os, struct, shutil
from PIL import Image, ImageDraw

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
SIZES = [16, 32, 48, 64, 128, 256]
BG = (20, 22, 31, 255)

logo = Image.open(os.path.join(ROOT, "assets/brand/logo.png")).convert("RGBA")

def tile(n):
    # Draw big, then shrink: smooth edges at every size.
    S = 1024
    img = Image.new("RGBA", (S, S), (0, 0, 0, 0))
    ImageDraw.Draw(img).rounded_rectangle([0, 0, S - 1, S - 1], radius=int(S * 0.22), fill=BG)
    w = int(S * 0.80)
    h = round(logo.height * w / logo.width)
    lg = logo.resize((w, h), Image.LANCZOS)
    img.alpha_composite(lg, ((S - w) // 2, (S - h) // 2))
    return img.resize((n, n), Image.LANCZOS)

def png_bytes(im):
    b = io.BytesIO(); im.save(b, "PNG", optimize=True); return b.getvalue()

icons = {n: png_bytes(tile(n)) for n in SIZES}
for n, d in icons.items():
    open(os.path.join(ROOT, f"assets/brand/icon-{n}.png"), "wb").write(d)
    if n in (16, 32, 48, 128):
        shutil.copy(os.path.join(ROOT, f"assets/brand/icon-{n}.png"), os.path.join(ROOT, f"internal/brand/icon-{n}.png"))
shutil.copy(os.path.join(ROOT, "assets/brand/icon-128.png"), os.path.join(ROOT, "internal/webui/static/icon.png"))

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

def build_rsrc():
    # Resource tree: type -> name -> language -> data entry
    leaves = []  # (rva placeholder, bytes)
    # RT_ICON (3): ids 1..n ; RT_GROUP_ICON (14): id 1 ; language 0x409
    res = {3: {}, 14: {}}
    for i, (n, d) in enumerate(ents, 1):
        res[3][i] = d
    grp = struct.pack("<HHH", 0, 1, len(ents))
    for i, (n, d) in enumerate(ents, 1):
        grp += struct.pack("<BBBBHHIH", n % 256, n % 256, 0, 0, 1, 32, len(d), i)
    res[14][1] = grp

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

def syso(machine, reloc_type):
    sec, relocs = build_rsrc()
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
print("ok")
