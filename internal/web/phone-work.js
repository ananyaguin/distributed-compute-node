"use strict";
// One picture strip, exactly as `swarm compute fractal` paints it (cmd/dcn/compute.go).
onmessage = (e) => {
  const { s, strips, w, h, iter, ss } = e.data;
  const cx = -0.7435669, cy = 0.1314023, span = 0.0022;
  const y0 = Math.floor((s * h) / strips), n = Math.floor(((s + 1) * h) / strips) - y0;
  const out = new Uint8Array(w * n * 3), q = ss * ss, logI = Math.log(iter + 1);
  const color = (k) => {
    if (k === iter) return [12, 12, 16];
    let t = Math.log(k + 1) / logI;
    t = Math.min(1, Math.max(0, (t - 0.32) / 0.5));
    const lerp = (a, b, u) => [a[0] + (b[0] - a[0]) * u, a[1] + (b[1] - a[1]) * u, a[2] + (b[2] - a[2]) * u];
    return t < 0.5 ? lerp([13, 13, 20], [255, 79, 26], t * 2) : lerp([255, 79, 26], [255, 236, 200], (t - 0.5) * 2);
  };
  let p = 0;
  for (let y = y0; y < y0 + n; y++) {
    for (let x = 0; x < w; x++) {
      let r = 0, g = 0, b = 0;
      for (let sy = 0; sy < ss; sy++) {
        const ci = cy + ((y + sy / ss) / h - 0.5) * span * h / w;
        for (let sx = 0; sx < ss; sx++) {
          const cr = cx + ((x + sx / ss) / w - 0.5) * span;
          let zr = 0, zi = 0, k = 0;
          while (k < iter && zr * zr + zi * zi < 4) { const t = zr * zr - zi * zi + cr; zi = 2 * zr * zi + ci; zr = t; k++; }
          const c = color(k); r += c[0]; g += c[1]; b += c[2];
        }
      }
      out[p++] = r / q; out[p++] = g / q; out[p++] = b / q; // Uint8Array truncates, like Go's byte()
    }
  }
  postMessage(out, [out.buffer]);
};
