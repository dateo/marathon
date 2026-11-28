// marathon mark ("Waypoint m") generator: writes the SVG masters in
// docs/images/brand/ (rules: docs/developer/ui-design.md, Brand).
//
// Needs two pinned packages, installed outside the repository:
//   npm install --no-save --prefix /tmp/brandtools opentype.js@1.3.4 @fontsource/ibm-plex-sans@5.1.0
//   (cd /tmp/brandtools && node /path/to/marathon/scripts/brand/logo.cjs /path/to/marathon/docs/images/brand)
// It reads IBM Plex Sans SemiBold and Medium (SIL OFL 1.1) from @fontsource and
// outlines the type; the masters contain no live text. The PNG files next to the
// masters are renders of the SVGs (any browser at the listed size).
// its last leg stops short and ends in a point on the baseline.
const fs = require('fs');
const path = require('path');
// Packages come from the working directory (see the install line above).
const opentype = require('module').createRequire(path.join(process.cwd(), 'index.js'))('opentype.js');

const OUT = process.argv[2] || 'out';
fs.mkdirSync(OUT, { recursive: true });
const FONTS = path.join(process.cwd(), 'node_modules/@fontsource/ibm-plex-sans/files/');
const semibold = opentype.loadSync(FONTS + 'ibm-plex-sans-latin-600-normal.woff');
const medium = opentype.loadSync(FONTS + 'ibm-plex-sans-latin-500-normal.woff');

const r2 = (v) => Math.round(v * 100) / 100;

// The m in a y-down space. ox: left edge, yb: baseline, H: x-height (stem top
// to baseline, before overshoot), s: stem, c: counter, o: overshoot of the
// arches, gap: space between the short leg's cap and the point, dot: point
// diameter.
function waypointM({ ox, yb, H, s, c, o, gap, dot }) {
  const R = s + c / 2;
  const r = c / 2;
  const cx0 = ox + R;
  const cx1 = cx0 + s + c;
  const yc = yb - H - o + R;
  const half = (s + c) / 2;
  const dy = Math.sqrt(R * R - half * half);
  const mid = cx0 + half;
  const right = cx1 + R;
  const legX = right - s / 2;
  const dotR = dot / 2;
  const dotCy = yb + o * 0.5 - dotR; // overshoot below the baseline, like round letters
  const capY = dotCy - dotR - gap - s / 2; // centre of the short leg's round end
  const d = [
    `M${r2(ox)} ${r2(yb)}`,
    `V${r2(yc)}`,
    `A${r2(R)} ${r2(R)} 0 0 1 ${r2(mid)} ${r2(yc - dy)}`,
    `A${r2(R)} ${r2(R)} 0 0 1 ${r2(right)} ${r2(yc)}`,
    `V${r2(capY)}`,
    `A${r2(s / 2)} ${r2(s / 2)} 0 0 1 ${r2(right - s)} ${r2(capY)}`,
    `V${r2(yc)}`,
    `A${r2(r)} ${r2(r)} 0 0 0 ${r2(cx1 - r)} ${r2(yc)}`,
    `V${r2(yb)}`,
    `H${r2(cx1 - r - s)}`,
    `V${r2(yc)}`,
    `A${r2(r)} ${r2(r)} 0 0 0 ${r2(cx0 - r)} ${r2(yc)}`,
    `V${r2(yb)}`,
    'Z',
  ].join(' ');
  const dotD = `M${r2(legX - dotR)} ${r2(dotCy)} A${r2(dotR)} ${r2(dotR)} 0 1 0 ${r2(legX + dotR)} ${r2(dotCy)} A${r2(dotR)} ${r2(dotR)} 0 1 0 ${r2(legX - dotR)} ${r2(dotCy)} Z`;
  return { d: d + ' ' + dotD, width: 3 * s + 2 * c, right };
}

function svg({ w, h, title, body }) {
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${w} ${h}" width="${w}" height="${h}" role="img" aria-labelledby="title">\n  <title id="title">${title}</title>\n${body}\n</svg>\n`;
}

// Text as one outlined path, y-down, baseline at y.
function textPath(font, text, x, y, size) {
  const p = font.getPath(text, x, y, size, { kerning: true });
  return { d: p.toPathData(2), adv: font.getAdvanceWidth(text, size, { kerning: true }) };
}

// ---------------------------------------------------------------- colours
// From broker/webui/public/vendor/dateo/tokens.css
const C = {
  brand: '#1f5fd1', fg: '#121823', fgMuted: '#465163',
  brandDark: '#5c95f2', fgDark: '#e8ecf2', fgMutedDark: '#b3bdcb',
  navBg: '#0f1724', white: '#ffffff', black: '#121823',
};

// ---------------------------------------------------------------- symbol
// 256 canvas; x-height 160, stem 34, counter 48 (Plex SemiBold's 1 : 1.41).
function symbolGeo(small) {
  const H = small ? 168 : 160;
  const s = small ? 42 : 34;
  const c = small ? 42 : 48;
  const width = 3 * s + 2 * c;
  const ox = (256 - width) / 2 - (small ? 1 : 1);
  const yb = 128 + H / 2 - 2; // optical centre: 2 units up
  return waypointM({ ox, yb, H, s, c, o: 3, gap: small ? 22 : 17, dot: small ? 46 : 38 });
}
const variants = {
  'light': { m: C.brand, text: C.fg, by: C.fgMuted },
  'dark': { m: C.brandDark, text: C.fgDark, by: C.fgMutedDark },
  'white': { m: C.white, text: C.white, by: 'rgba(255,255,255,0.75)' },
  'black': { m: C.black, text: C.black, by: C.black },
};

for (const small of [false, true]) {
  const g = symbolGeo(small);
  for (const [name, col] of Object.entries(variants)) {
    const file = `marathon-symbol${small ? '-small' : ''}-${name}.svg`;
    fs.writeFileSync(path.join(OUT, file), svg({ w: 256, h: 256, title: 'marathon', body: `  <path fill="${col.m}" fill-rule="nonzero" d="${g.d}"/>` }));
  }
}

// App icon / favicon tile: small cut, white on brand, rounded square (22 %).
{
  const g = symbolGeo(true);
  // scale the 256 symbol to 64 % of the tile, centred
  const k = 0.64;
  const t = (256 - 256 * k) / 2;
  fs.writeFileSync(path.join(OUT, 'marathon-app-icon.svg'), svg({ w: 256, h: 256, title: 'marathon',
    body: `  <rect width="256" height="256" rx="56" fill="${C.brand}"/>\n  <path fill="${C.white}" transform="translate(${t} ${t}) scale(${k})" d="${g.d}"/>` }));
}

// ---------------------------------------------------------------- wordmark
// Font units scaled so the x-height is 100 (Plex SemiBold: 522 units).
const SIZE = 1000 * 100 / 522; // font size that gives x-height 100
const k = SIZE / 1000;
const PAD = 8;
const baseline = PAD + 107; // ascender of t/h ≈ 740 units → 142; keep h within the box
function wordmark(withBy) {
  // m in Plex proportions: stem 128, counter 181, x-height 522, overshoot 12 (font units)
  const s = 128 * k, c = 181 * k, H = 522 * k, o = 12 * k;
  const ox = PAD;
  // ascender: 'h' and 't' reach 740/665 units
  const asc = 740 * k;
  const yb = PAD + asc;
  const mm = waypointM({ ox, yb, H, s, c, o, gap: 0.5 * s, dot: 1.12 * s });
  // Plex's own m: lsb 74, advance 888, right side bearing 68; keep its spacing
  const rsb = 68 * k;
  const x = ox + mm.width + rsb + 46 * k; // extra room, so the point belongs to the m
  const rest = textPath(semibold, 'arathon', x, yb, SIZE);
  let w = Math.ceil(x + rest.adv - 0 + PAD - 20 * k);
  let h = Math.ceil(yb + 12 * k + PAD);
  let by = '';
  if (withBy) {
    // "by dateo" at 30 % of the wordmark's size, right-aligned under it, Plex Medium
    const bsize = SIZE * 0.3 * 1.25;
    const adv = medium.getAdvanceWidth('by dateo', bsize);
    const right = x + rest.adv - 30 * k;
    const byY = yb + 0.9 * (bsize * 0.74) + 34;
    const t = textPath(medium, 'by dateo', right - adv, byY, bsize);
    by = t.d;
    h = Math.ceil(byY + bsize * 0.22 + PAD);
  }
  return { m: mm.d, rest: rest.d, by, w, h };
}

for (const withBy of [false, true]) {
  const wm = wordmark(withBy);
  for (const [name, col] of Object.entries(variants)) {
    const file = `marathon-wordmark${withBy ? '-by-dateo' : ''}-${name}.svg`;
    let body = `  <g id="symbol"><path fill="${col.m}" d="${wm.m}"/></g>\n  <g id="wordmark"><path fill="${col.text}" d="${wm.rest}"/></g>`;
    if (withBy) {
      const fill = col.by.startsWith('rgba') ? `fill="#ffffff" fill-opacity="0.75"` : `fill="${col.by}"`;
      body += `\n  <g id="endorsement"><path ${fill} d="${wm.by}"/></g>`;
    }
    fs.writeFileSync(path.join(OUT, file), svg({ w: wm.w, h: wm.h, title: withBy ? 'marathon by dateo' : 'marathon', body }));
  }
}
console.log('written to', OUT);
