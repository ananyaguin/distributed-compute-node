#!/usr/bin/env python3
"""Render a 4K fractal image on every machine in the swarm.

The picture is cut into horizontal strips; each strip is one task, so every free core in the
group renders a different strip at the same time. When all strips are back they are stitched
into render.png. Needs only python3 on each machine.

    python3 demo/render.py               # 120 strips of a 4K image, about a minute on two machines
    python3 demo/render.py --samples 1   # 9x less work, for a quick check
"""
import argparse, os, subprocess, sys, time, zlib, struct

WORKER = r'''
import sys
s, n, w, h, it, ss = map(int, sys.argv[1:7]); out = sys.argv[7]
cx, cy, span = -0.7435669, 0.1314023, 0.0022
def color(k):
    if k == it:
        return (11, 11, 18)
    t = k / it
    return (255 * min(1, 36 * (1 - t) * t ** 3), 255 * min(1, 45 * (1 - t) ** 2 * t ** 2), 255 * min(1, 18.7 * (1 - t) ** 3 * t + 0.08))
buf = bytearray()
for y in range(s * h // n, (s + 1) * h // n):
    for x in range(w):
        r = g = b = 0.0
        for sy in range(ss):              # ss x ss samples per pixel: smooth edges, ss*ss times the work
            ci = cy + ((y + sy / ss) / h - 0.5) * span * h / w
            for sx in range(ss):
                cr = cx + ((x + sx / ss) / w - 0.5) * span
                zr = zi = 0.0; k = 0
                while k < it and zr * zr + zi * zi < 4.0:
                    zr, zi = zr * zr - zi * zi + cr, 2 * zr * zi + ci; k += 1
                c = color(k); r += c[0]; g += c[1]; b += c[2]
        q = ss * ss
        buf += bytes((int(r / q), int(g / q), int(b / q)))
open(out + "/strip.rgb", "wb").write(buf)
'''

def png(path, w, h, rgb):
    raw = b"".join(b"\x00" + rgb[y * w * 3:(y + 1) * w * 3] for y in range(h))
    chunk = lambda t, d: struct.pack(">I", len(d)) + t + d + struct.pack(">I", zlib.crc32(t + d))
    open(path, "wb").write(b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0)) + chunk(b"IDAT", zlib.compress(raw, 6)) + chunk(b"IEND", b""))

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--strips", type=int, default=120)
    ap.add_argument("--width", type=int, default=3840)
    ap.add_argument("--height", type=int, default=2160)
    ap.add_argument("--iter", type=int, default=5000)
    ap.add_argument("--samples", type=int, default=3, help="samples per pixel side; 1 is 9x faster than 3")
    a = ap.parse_args()
    t0 = time.time()
    r = subprocess.run(["swarm", "run", "--name", "fractal", "--range", f"0-{a.strips - 1}", "--",
                        "python3", "-c", WORKER, "{item}", str(a.strips), str(a.width), str(a.height), str(a.iter), str(a.samples), "{out}"],
                       capture_output=True, text=True)
    sys.stdout.write(r.stdout[-400:]); sys.stderr.write(r.stderr[-400:])
    wall = time.time() - t0
    job = next((l.split()[1].rstrip(":") for l in r.stdout.splitlines() if l.startswith("job ")), None)
    if r.returncode or not job:
        sys.exit("render failed")
    rgb = b"".join(open(os.path.join(f"swarm-{job}", str(i), "strip.rgb"), "rb").read() for i in range(a.strips))
    png("render.png", a.width, a.height, rgb)
    print(f"render.png: {a.width}x{a.height}, {a.strips} strips, finished in {wall:.0f} s. Open the dashboard to see the speedup.")

if __name__ == "__main__":
    main()
