// Avatars: a cartoon face drawn as stacked SVG layers (back hair, face,
// eyes, mouth, front hair or hat) on a 100×100 canvas. The option ids must
// match internal/game/avatar.go (a Go test checks this).

const AVATAR_PARTS = {
  face: [
    ["human", "Human"], ["alien", "Alien"], ["cat", "Cat"], ["dog", "Dog"],
    ["bear", "Bear"], ["frog", "Frog"], ["robot", "Robot"],
  ],
  hair: [
    ["none", "Bald"], ["short", "Short"], ["long", "Long"], ["curly", "Curly"], ["afro", "Afro"],
    ["mohawk", "Mohawk"], ["bun", "Bun"], ["beanie", "Beanie"], ["cap", "Cap"], ["tophat", "Top hat"],
    ["crown", "Crown"], ["party", "Party hat"], ["headphones", "Headphones"],
  ],
  eyes: [
    ["normal", "Normal"], ["happy", "Happy"], ["sleepy", "Sleepy"], ["wink", "Wink"], ["big", "Big"],
    ["angry", "Angry"], ["round-glasses", "Round glasses"], ["square-glasses", "Square glasses"],
    ["shades", "Shades"], ["star-shades", "Star shades"], ["patch", "Eye patch"],
  ],
  mouth: [
    ["smile", "Smile"], ["grin", "Grin"], ["open", "Surprised"], ["smirk", "Smirk"], ["frown", "Frown"],
    ["tongue", "Tongue out"], ["teeth", "Buck teeth"], ["fangs", "Fangs"], ["moustache", "Moustache"],
    ["beard", "Beard"],
  ],
};

const AV_INK = "#1b1714";
const AV_DEFAULT = { face: "human", skin: "#e8b48f", hair: "short", hairColor: "#5a3a22", eyes: "normal", mouth: "smile" };

// Lighten (amt > 0) or darken (amt < 0) a #rrggbb colour.
function avShade(hex, amt) {
  const n = parseInt(hex.slice(1), 16);
  const t = amt < 0 ? 0 : 255, p = Math.abs(amt);
  const mix = (c) => Math.round(c + (t - c) * p);
  return "#" + ((1 << 24) | (mix(n >> 16) << 16) | (mix((n >> 8) & 255) << 8) | mix(n & 255)).toString(16).slice(1);
}

const avLine = (d, w = 3, color = AV_INK) =>
  `<path d="${d}" fill="none" stroke="${color}" stroke-width="${w}" stroke-linecap="round" stroke-linejoin="round"/>`;

// --- faces (skin colour s) -----------------------------------------------------
const AV_CHEEKS = `<circle cx="31" cy="64" r="5" fill="#ff6b6b" opacity=".22"/><circle cx="69" cy="64" r="5" fill="#ff6b6b" opacity=".22"/>`;
const AV_FACES = {
  human: (s) => `<circle cx="20" cy="56" r="7" fill="${s}"/><circle cx="80" cy="56" r="7" fill="${s}"/>
    <ellipse cx="50" cy="55" rx="30" ry="33" fill="${s}"/>${AV_CHEEKS}`,
  alien: (s) => {
    const d = avShade(s, -0.3);
    return `${avLine("M38 26 L30 9 M62 26 L70 9", 3, d)}<circle cx="30" cy="8" r="4.5" fill="${d}"/><circle cx="70" cy="8" r="4.5" fill="${d}"/>
      <path d="M50 20 C82 20 90 44 81 64 C72 84 60 92 50 92 C40 92 28 84 19 64 C10 44 18 20 50 20Z" fill="${s}"/>`;
  },
  cat: (s) => {
    const l = avShade(s, 0.4);
    return `<path d="M22 42 L26 8 L48 28Z M78 42 L74 8 L52 28Z" fill="${s}"/><path d="M27 32 L29 16 L40 27Z M73 32 L71 16 L60 27Z" fill="${l}"/>
      <circle cx="50" cy="57" r="32" fill="${s}"/>
      <path d="M46 63 L54 63 L50 67.5Z" fill="#e07a8a"/>
      <g opacity=".5">${avLine("M30 66 L13 62 M30 70 L13 72 M70 66 L87 62 M70 70 L87 72", 1.5)}</g>`;
  },
  dog: (s) => {
    const d = avShade(s, -0.35), l = avShade(s, 0.45);
    return `<ellipse cx="50" cy="56" rx="30" ry="32" fill="${s}"/>
      <ellipse cx="21" cy="52" rx="10" ry="21" fill="${d}" transform="rotate(18 21 52)"/>
      <ellipse cx="79" cy="52" rx="10" ry="21" fill="${d}" transform="rotate(-18 79 52)"/>
      <ellipse cx="50" cy="71" rx="17" ry="13" fill="${l}"/><ellipse cx="50" cy="63" rx="6" ry="4" fill="${AV_INK}"/>`;
  },
  bear: (s) => {
    const l = avShade(s, 0.4);
    return `<circle cx="25" cy="31" r="11" fill="${s}"/><circle cx="75" cy="31" r="11" fill="${s}"/>
      <circle cx="25" cy="31" r="6" fill="${l}"/><circle cx="75" cy="31" r="6" fill="${l}"/>
      <circle cx="50" cy="57" r="32" fill="${s}"/>
      <ellipse cx="50" cy="71" rx="14" ry="11" fill="${l}"/><ellipse cx="50" cy="64" rx="5" ry="3.5" fill="${AV_INK}"/>`;
  },
  frog: (s) => `<circle cx="34" cy="42" r="14" fill="${s}"/><circle cx="66" cy="42" r="14" fill="${s}"/>
    <ellipse cx="50" cy="63" rx="38" ry="27" fill="${s}"/>${AV_CHEEKS}`,
  robot: (s) => {
    const d = avShade(s, -0.3);
    return `${avLine("M50 24 L50 11", 3, d)}<circle cx="50" cy="9" r="4.5" fill="#ff4b3e"/>
      <rect x="12" y="47" width="10" height="16" rx="3" fill="${d}"/><rect x="78" y="47" width="10" height="16" rx="3" fill="${d}"/>
      <rect x="20" y="24" width="60" height="64" rx="10" fill="${s}"/>
      <circle cx="27" cy="31" r="1.8" fill="${d}"/><circle cx="73" cy="31" r="1.8" fill="${d}"/>
      <circle cx="27" cy="81" r="1.8" fill="${d}"/><circle cx="73" cy="81" r="1.8" fill="${d}"/>`;
  },
};
// Faces with their own ears or antennae only wear hats (plus the mohawk);
// other hairstyles would cover their ears.
const AV_HAIR_OK = { human: true, alien: true };
const AV_ANY_FACE = new Set(["beanie", "cap", "tophat", "crown", "party", "headphones", "mohawk", "none"]);

// --- hair and hats (colour c): drawn behind the face ("back") or over it ("front")
const avFringe = (c) => `<path d="M19 52 C17 18 40 13 50 13 C62 13 84 18 81 52 C77 36 66 28 50 30 C36 30 24 37 19 52Z" fill="${c}"/>`;
function avCurls(c, rad, r) {
  let out = "";
  for (let a = 190; a <= 350; a += 20) {
    const t = (a * Math.PI) / 180;
    out += `<circle cx="${(50 + rad * Math.cos(t)).toFixed(1)}" cy="${(50 + rad * Math.sin(t)).toFixed(1)}" r="${r}" fill="${c}"/>`;
  }
  return out;
}
function avStar(cx, cy, R, r) {
  const pts = [];
  for (let i = 0; i < 10; i++) {
    const t = -Math.PI / 2 + (i * Math.PI) / 5, k = i % 2 ? r : R;
    pts.push(`${(cx + k * Math.cos(t)).toFixed(1)},${(cy + k * Math.sin(t)).toFixed(1)}`);
  }
  return pts.join(" ");
}
const AV_HAIR = {
  none: {},
  short: { front: avFringe },
  long: { back: (c) => `<path d="M17 50 C15 12 85 12 83 50 L87 95 L13 95Z" fill="${c}"/>`, front: avFringe },
  curly: { front: (c) => avCurls(c, 31, 9) },
  afro: { back: (c) => `<circle cx="50" cy="44" r="43" fill="${c}"/>`, front: (c) => avCurls(c, 30, 8) },
  mohawk: { front: (c) => `<polygon points="42,32 39,11 46,17 50,1 54,17 61,11 58,32" fill="${c}"/>` },
  bun: { front: (c) => `<circle cx="50" cy="13" r="11" fill="${c}"/>${avFringe(c)}` },
  beanie: { front: (c) => { const d = avShade(c, -0.3); return `<circle cx="50" cy="5" r="7" fill="${d}"/>
    <path d="M18 40 C18 2 82 2 82 40Z" fill="${c}"/><rect x="16" y="32" width="68" height="11" rx="4" fill="${d}"/>`; } },
  cap: { front: (c) => { const d = avShade(c, -0.3); return `<path d="M20 43 C20 10 80 10 80 43Z" fill="${c}"/>
    <path d="M58 40 Q90 34 97 44 Q80 49 58 46Z" fill="${d}"/><circle cx="50" cy="13" r="3" fill="${d}"/>`; } },
  tophat: { front: (c) => `<rect x="31" y="1" width="38" height="29" rx="2" fill="#1f1c1a"/>
    <rect x="31" y="21" width="38" height="6" fill="${c}"/><ellipse cx="50" cy="30" rx="31" ry="5.5" fill="#1f1c1a"/>` },
  crown: { front: (c) => `<polygon points="22,34 24,9 37,22 50,3 63,22 76,9 78,34" fill="#ffcc00" stroke="#b8860b" stroke-width="2" stroke-linejoin="round"/>
    <circle cx="50" cy="27" r="3.5" fill="${c}"/><circle cx="34" cy="29" r="2.5" fill="${c}"/><circle cx="66" cy="29" r="2.5" fill="${c}"/>` },
  party: { front: (c) => `<polygon points="34,30 50,1 66,30" fill="${c}"/>
    <g opacity=".6">${avLine("M41 18 L59 18 M37 25 L63 25", 3, "#fff")}</g><circle cx="50" cy="3" r="4.5" fill="#fff"/>` },
  headphones: { front: (c) => `${avLine("M15 55 C15 8 85 8 85 55", 5)}
    <rect x="8" y="44" width="15" height="25" rx="6" fill="${c}"/><rect x="77" y="44" width="15" height="25" rx="6" fill="${c}"/>` },
};

// --- eyes (left eye at 38,52, right at 62,52) -------------------------------------
const avDot = (x) => `<circle cx="${x}" cy="52" r="4" fill="${AV_INK}"/><circle cx="${x + 1.4}" cy="50.6" r="1.3" fill="#fff"/>`;
const avArcUp = (x) => avLine(`M${x - 5} 54 Q${x} 46 ${x + 5} 54`);
const avBridge = avLine("M47 52 Q50 49 53 52", 2.5);
const AV_EYES = {
  normal: () => avDot(38) + avDot(62),
  happy: () => avArcUp(38) + avArcUp(62),
  sleepy: () => avLine("M33 52 Q38 57 43 52 M57 52 Q62 57 67 52"),
  wink: () => avDot(38) + avArcUp(62),
  big: () => [38, 62].map((x) => `<circle cx="${x}" cy="51" r="8.5" fill="#fff" stroke="${AV_INK}" stroke-width="1.5"/>
    <circle cx="${x}" cy="52" r="5" fill="${AV_INK}"/><circle cx="${x + 2}" cy="49.5" r="2" fill="#fff"/>`).join(""),
  angry: () => avDot(38) + avDot(62) + avLine("M30 42 L45 47 M70 42 L55 47"),
  "round-glasses": () => avDot(38) + avDot(62) + avBridge + avLine("M29 50 L20 48 M71 50 L80 48", 2.5) +
    [38, 62].map((x) => `<circle cx="${x}" cy="52" r="9" fill="#fff" fill-opacity=".15" stroke="${AV_INK}" stroke-width="2.5"/>`).join(""),
  "square-glasses": () => avDot(38) + avDot(62) + avLine("M47 51 L53 51 M28 49 L20 48 M72 49 L80 48", 2.5) +
    [29, 53].map((x) => `<rect x="${x}" y="45" width="18" height="14" rx="3" fill="#fff" fill-opacity=".15" stroke="${AV_INK}" stroke-width="2.5"/>`).join(""),
  shades: () => avLine("M46 50 L54 50 M27 49 L20 48 M73 49 L80 48", 2.5) +
    [27, 52].map((x) => `<rect x="${x}" y="45" width="21" height="13" rx="5" fill="#141210"/>`).join("") +
    `<g opacity=".5">${avLine("M31 49 L35 49 M56 49 L60 49", 1.5, "#fff")}</g>`,
  "star-shades": () => avBridge + [38, 62].map((x) =>
    `<polygon points="${avStar(x, 52, 12, 5.5)}" fill="#ff5fa2" stroke="${AV_INK}" stroke-width="1.5" stroke-linejoin="round"/>`).join(""),
  patch: () => avDot(62) + avLine("M19 42 L81 45", 2) + `<ellipse cx="38" cy="53" rx="9" ry="8" fill="${AV_INK}"/>`,
};

// --- mouths (centre 50,72; c = hair colour for facial hair) -----------------------
const avSmile = avLine("M40 70 Q50 80 60 70");
const AV_MOUTHS = {
  smile: () => avSmile,
  grin: () => `<path d="M37 68 Q50 88 63 68Z" fill="#fff" stroke="${AV_INK}" stroke-width="2.5" stroke-linejoin="round"/>`,
  open: () => `<ellipse cx="50" cy="73" rx="5" ry="6.5" fill="${AV_INK}"/>`,
  smirk: () => avLine("M42 73 Q52 77 60 68"),
  frown: () => avLine("M41 76 Q50 67 59 76"),
  tongue: () => `<path d="M45 74 Q45 84 50 84 Q55 84 55 74Z" fill="#e0607a"/>` + avSmile,
  teeth: () => avSmile + `<rect x="45" y="74" width="5" height="6" fill="#fff" stroke="${AV_INK}" stroke-width="1.5"/>
    <rect x="50" y="74" width="5" height="6" fill="#fff" stroke="${AV_INK}" stroke-width="1.5"/>`,
  fangs: () => avSmile + `<path d="M43 73 L45.5 80 L48 74Z M52 74 L54.5 80 L57 73Z" fill="#fff" stroke="${AV_INK}" stroke-width="1.2" stroke-linejoin="round"/>`,
  moustache: (c) => avLine("M44 77 Q50 80 56 77", 2.5) +
    `<path d="M50 68 C44 62 34 64 31 71 C38 69 44 72 50 70 C56 72 62 69 69 71 C66 64 56 62 50 68Z" fill="${c}"/>`,
  beard: (c) => `<path d="M21 58 Q23 96 50 97 Q77 96 79 58 Q70 81 50 81 Q30 81 21 58Z" fill="${c}"/>` + avLine("M44 72 Q50 75 56 72", 2.5),
};

// Faces with a nose above the mouth (a moustache is moved down to clear it).
const AV_MUZZLE = new Set(["cat", "dog", "bear"]);

// avatarSVG draws an avatar. Unknown parts or bad colours fall back to defaults.
function avatarSVG(a, size = 40) {
  a = { ...AV_DEFAULT, ...(a || {}) };
  const color = (v, def) => (/^#[0-9a-f]{6}$/i.test(v) ? v : def);
  const skin = color(a.skin, AV_DEFAULT.skin), hc = color(a.hairColor, AV_DEFAULT.hairColor);
  const face = AV_FACES[a.face] || AV_FACES.human;
  const hairOk = AV_HAIR_OK[a.face] || AV_ANY_FACE.has(a.hair);
  const hair = (hairOk && AV_HAIR[a.hair]) || {};
  const eyes = AV_EYES[a.eyes] || AV_EYES.normal;
  const mouth = AV_MOUTHS[a.mouth] || AV_MOUTHS.smile;
  return `<svg class="avatar" viewBox="0 0 100 100" width="${size}" height="${size}" aria-hidden="true">${
    hair.back ? hair.back(hc) : ""}${face(skin)}${eyes()}${
    a.mouth === "moustache" && AV_MUZZLE.has(a.face) ? `<g transform="translate(0 5)">${mouth(hc)}</g>` : mouth(hc)}${
    hair.front ? hair.front(hc) : ""}</svg>`;
}

function randomAvatarLook() {
  const any = (list) => list[Math.floor(Math.random() * list.length)][0];
  const hex = () => "#" + Math.floor(Math.random() * 0x1000000).toString(16).padStart(6, "0");
  return {
    face: any(AVATAR_PARTS.face), hair: any(AVATAR_PARTS.hair), eyes: any(AVATAR_PARTS.eyes),
    mouth: any(AVATAR_PARTS.mouth), skin: hex(), hairColor: hex(),
  };
}
