const HUE = ['#8b93a1', '#17a398', '#4fa83d', '#e0a100', '#f07f13', '#e4492f', '#d42a74', '#8a3fd1', '#3a3f8f'];
const mix = (a, b, p) => `color-mix(in oklab, ${a} ${p}%, ${b})`;
export function art(m, w, h, night = false) {
  let s = [...m.name].reduce((a, c) => (a * 31 + c.charCodeAt(0)) % 2147483647, 7) || 1;
  const r = (a, b) => { s = s * 16807 % 2147483647; return a + (b - a) * (s / 2147483647); };
  const c = HUE[m.tier], base = night ? '#0c1016' : '#ffffff';
  const top = mix(c, night ? '#06080c' : '#20264a', night ? 34 : 78), low = mix(c, base, night ? 62 : 30);
  let o = '';
  o += `<circle cx="${r(.1, .9) * w}" cy="${r(.14, .42) * h}" r="${r(.07, .19) * h}" style="fill:${mix('#fff', c, night ? 45 : 70)}" opacity=".8"/>`;
  const n = 3 + Math.floor(r(0, 2.99));
  for (let i = 0; i < n; i++) {
    const d = (i + 1) / n, side = (i % 2 ? 1 : -1) * (r(0, 1) > .15 ? 1 : -1), len = w * (.28 + .5 * d), x = w / 2 + side * w * r(.05, .3) - len / 2;
    const y = h * (.4 + .42 * d), tilt = side * h * r(.05, .2) * d, rise = h * (.1 + .2 * d), dep = h * (.12 + .26 * d), k = w * .07 * d;
    const A = [x, y - rise - tilt], B = [x + len, y - rise + tilt], f = (a, b) => a.map((v, j) => (v + b[j]).toFixed(1)).join(' ');
    const lit = mix(c, night ? '#e9eef5' : '#fff', night ? 72 - 20 * d : 60 + 24 * d), dark = mix(c, '#0d1024', 35 + 25 * (1 - d));
    o += `<path d="M${f(A, [0, 0])}L${f(B, [0, 0])}L${f(B, [k, -dep * .3 + rise])}L${f(A, [k, -dep * .3 + rise])}Z" style="fill:${dark}"/>`;
    o += `<path d="M${f(A, [0, 0])}L${f(B, [0, 0])}L${f(B, [-k, dep + rise])}L${f(A, [-k, dep + rise])}Z" style="fill:${lit}"/>`;
    for (let j = 1; j < 4; j++) { const q = j / 4; o += `<path d="M${f(A, [-k * q, (dep + rise) * q])}L${f(B, [-k * q, (dep + rise) * q])}" style="stroke:${dark}" stroke-opacity=".28" stroke-width="${1 + d}"/>`; }
    o += `<path d="M${f(A, [0, 0])}L${f(B, [0, 0])}" stroke="#fff" stroke-opacity=".75" stroke-width="${1 + 1.5 * d}"/>`;
  }
  // The sky is a CSS background. A gradient inside needs an id, and the same picture can be on the page more than once.
  return `<svg class="art" style="background:linear-gradient(${top},${low})" viewBox="0 0 ${w} ${h}" preserveAspectRatio="xMidYMid slice" aria-hidden="true">${o}</svg>`;
}
