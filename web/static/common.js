// Shared helpers for every page.
const $ = (sel, el = document) => el.querySelector(sel);
const $$ = (sel, el = document) => [...el.querySelectorAll(sel)];
// Every possible multiple-choice letter; each question uses the first N (state.mc.choices).
const CHOICES = ["A", "B", "C", "D", "E", "F", "G"];
const choiceColor = (c) => `var(--${c.toLowerCase()})`;
// Modes that use the buzzers ("hard" = expert round: buzzer with a round owner and steals).
const isBuzzMode = (mode) => mode === "buzzer" || mode === "hard";
// Where the Go backend lives. Empty = same server that served this page (see config.js).
// GAMESHOW_API is the old name, still honoured so existing config.js files keep working.
const API_BASE = String(window.GAMENIGHT_API || window.GAMESHOW_API || "").replace(/\/+$/, "");

function qs(name) {
  return new URLSearchParams(location.search).get(name);
}

function esc(s) {
  return String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);
}

const store = {
  get(k) { try { return localStorage.getItem(k); } catch { return null; } },
  set(k, v) { try { localStorage.setItem(k, v); } catch {} },
  del(k) { try { localStorage.removeItem(k); } catch {} },
};

async function api(path, body) {
  const res = await fetch(API_BASE + path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body || {}),
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || "Something went wrong");
  return data;
}

// Updates are drawn as soon as the page is free, and only the latest one. After
// drawing, the page rests for as long as that took. So in a busy round a slow TV
// skips some updates instead of falling further and further behind.
// While something is being pressed they wait: redrawing would replace the button
// under the finger, and the browser then drops the click.
const MAX_HOLD_MS = 1000;
let holding = null; // the timer that ends the wait
let latestUpdate = null; // not drawn yet
let freeAt = 0; // when the rest is over

function hold(ms) {
  clearTimeout(holding);
  holding = setTimeout(drawLatest, ms);
}
function drawLatest() {
  clearTimeout(holding);
  holding = null;
  if (!latestUpdate) return;
  const update = latestUpdate, start = performance.now();
  latestUpdate = null;
  update();
  const end = performance.now();
  freeAt = end + (end - start);
}
function drawWhenFree(update) {
  latestUpdate = update;
  if (document.hidden) drawLatest(); // browsers slow down the timers of a background tab, but its sounds should be on time
  else if (!holding) hold(Math.max(0, freeAt - performance.now()));
}
addEventListener("pointerdown", (e) => { if (!e.target.closest(".buzz")) hold(MAX_HOLD_MS); }, true); // .buzz doesn't wait for the click
addEventListener("pointerup", () => { if (holding) hold(60); }, true); // on a phone the click comes a moment later
addEventListener("pointercancel", () => { if (holding) hold(0); }, true); // it was a scroll
addEventListener("click", () => { if (holding) hold(0); }, true);

// Subscribe to live room state. Every message is the full state, so after any
// reconnect the page is immediately up to date.
//
// The browser's EventSource retries some failures on its own, but a stream can
// also die silently (phone sleeps, Wi-Fi <-> mobile data, a proxy drops it)
// or be given up for good after an error. Then the page would freeze until a
// manual refresh. So we also:
//   - reconnect if nothing (not even the server's 15s ping) arrives for 40s,
//   - retry with backoff when EventSource gives up (readyState CLOSED),
//   - reconnect whenever the tab/phone comes back to the foreground.
// Phones answer the pings, so the server notices when one has dropped off.
function connect(params, onState, onConn) {
  const pong = params.role === "player";
  const url = API_BASE + "/api/events?" + new URLSearchParams(pong ? { ...params, pong: 1 } : params);
  let es = null, timer = null, stopped = false, backoff = 1000;

  const status = (ok) => onConn && onConn(ok);
  const arm = (ms, fn) => { clearTimeout(timer); timer = setTimeout(fn, ms); };
  const alive = () => arm(40000, restart);

  function open() {
    es = new EventSource(url);
    alive();
    es.onopen = () => { backoff = 1000; status(true); alive(); };
    es.addEventListener("ping", () => {
      alive();
      if (pong) api("/api/player", { code: params.code, token: params.token, action: "pong" }).catch(() => {});
    });
    es.onmessage = (e) => {
      alive();
      const s = JSON.parse(e.data);
      s.at = performance.now(); // the time left on any clock in it counts from here
      if (s.ended || s.error) stop();
      drawWhenFree(() => onState(s));
    };
    es.onerror = () => {
      status(false);
      if (es.readyState === EventSource.CLOSED && !stopped) {
        arm(backoff, restart);
        backoff = Math.min(backoff * 2, 15000);
      }
    };
  }
  function restart() {
    if (stopped) return;
    if (es) es.close();
    status(false);
    open();
  }
  function stop() {
    stopped = true;
    clearTimeout(timer);
    if (es) es.close();
  }
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "visible") restart();
  });
  window.addEventListener("online", restart);

  open();
  return { close: stop };
}

// 1st, 2nd, 3rd, 4th, ... 11th, 12th, 13th, 21st ...
function ordinal(n) {
  const t = n % 100;
  const suf = t >= 11 && t <= 13 ? "th" : ({ 1: "st", 2: "nd", 3: "rd" })[n % 10] || "th";
  return n + suf;
}

// A random id this browser keeps, sent when joining so the host's "remove"
// also stops the same phone from simply joining again.
function deviceId() {
  let id = store.get("gs_device");
  if (!id) {
    id = Array.from(crypto.getRandomValues(new Uint8Array(12)), (b) => b.toString(16).padStart(2, "0")).join("");
    store.set("gs_device", id);
  }
  return id;
}

// Scores the host has hidden come through as null: show "?" instead.
const scoreText = (n) => (n == null ? "?" : String(n));

// Players sorted by score, with ranks (ties share a rank).
function standings(players) {
  const sorted = [...players].sort((a, b) => b.score - a.score);
  let rank = 0, prev = null;
  return sorted.map((p, i) => {
    if (p.score !== prev) rank = i + 1;
    prev = p.score;
    return { ...p, rank };
  });
}

// +5 / −5 style point changes, and a HH:MM:SS clock for log entries.
const signed = (n) => (n > 0 ? `+${n}` : `−${Math.abs(n)}`);
const clock = (ms) => new Date(ms).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });

// Saves rows as a spreadsheet file. Contestants pick their own names, so text
// that a spreadsheet would run as a formula ("=…") gets a ' in front.
function downloadCsv(filename, rows) {
  const cell = (v) => {
    const text = typeof v === "string" && /^[=+\-@\t\r]/.test(v) ? "'" + v : String(v);
    return `"${text.replace(/"/g, '""')}"`;
  };
  // The BOM tells Excel it's UTF-8. Without it, accents and Chinese come out garbled.
  const blob = new Blob(["\uFEFF" + rows.map((r) => r.map(cell).join(",")).join("\n")], { type: "text/csv" });
  const a = document.createElement("a");
  a.href = URL.createObjectURL(blob);
  a.download = filename;
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 1000);
}

function toast(msg) {
  let t = $("#toast");
  if (!t) {
    t = document.createElement("div");
    t.id = "toast";
    document.body.appendChild(t);
  }
  t.textContent = msg;
  t.classList.add("show");
  clearTimeout(toast._t);
  toast._t = setTimeout(() => t.classList.remove("show"), 2600);
}

// The address contestants should use to join. If this page was opened on
// localhost, that's useless to phones, so ask the server for its Wi-Fi address.
async function joinBase() {
  if (!["localhost", "127.0.0.1", "[::1]"].includes(location.hostname)) return location.origin;
  try {
    const info = await (await fetch(API_BASE + "/api/info")).json();
    if (info.lanUrl) return info.lanUrl.replace(/\/+$/, "");
  } catch {}
  return location.origin;
}

function joinUrl(base, code) {
  return `${base}/play?code=${encodeURIComponent(code)}`;
}

// QR code, drawn by vendor/qrcode.min.js.
function renderQR(el, text) {
  if (!el) return;
  if (typeof qrcode !== "function") { el.hidden = true; return; }
  const qr = qrcode(0, "M");
  qr.addData(text);
  qr.make();
  el.innerHTML = qr.createSvgTag({ cellSize: 4, margin: 2, scalable: true });
  el.hidden = false;
}

// --- sound -------------------------------------------------------------
let audioCtx = null;
function unlockAudio() {
  try {
    audioCtx = audioCtx || new (window.AudioContext || window.webkitAudioContext)();
    if (audioCtx.state === "suspended") audioCtx.resume();
    loadClips();
  } catch {}
  return audioCtx;
}

// Recorded clips in /sounds, decoded once the audio context exists.
// Until a clip has loaded (or if it fails), its synthesized tone plays instead.
const CLIPS = { buzz: "/sounds/buzz.mp3", correct: "/sounds/correct.mp3", wrong: "/sounds/incorrect.mp3", steal: "/sounds/steal.mp3" };
const clipBuffers = {};
let clipsRequested = false;
function loadClips() {
  if (clipsRequested || !audioCtx) return;
  clipsRequested = true;
  for (const [name, url] of Object.entries(CLIPS)) {
    fetch(url)
      .then((r) => (r.ok ? r.arrayBuffer() : Promise.reject(r.status)))
      .then((data) => new Promise((ok, fail) => audioCtx.decodeAudioData(data, ok, fail)))
      .then((buf) => (clipBuffers[name] = buf))
      .catch(() => {});
  }
}
function playClip(name) {
  const buf = audioCtx && clipBuffers[name];
  if (!buf) return false;
  const src = audioCtx.createBufferSource();
  src.buffer = buf;
  src.connect(audioCtx.destination);
  src.start();
  return true;
}
function tone(freq, start, dur, type = "square", vol = 0.12) {
  if (!audioCtx) return;
  const o = audioCtx.createOscillator();
  const g = audioCtx.createGain();
  o.type = type;
  o.frequency.value = freq;
  const t = audioCtx.currentTime + start;
  g.gain.setValueAtTime(vol, t);
  g.gain.exponentialRampToValueAtTime(0.0001, t + dur);
  o.connect(g).connect(audioCtx.destination);
  o.start(t);
  o.stop(t + dur);
}
const sounds = {
  buzz() { if (!playClip("buzz")) { tone(220, 0, 0.35, "sawtooth", 0.15); tone(330, 0, 0.35, "square", 0.06); } },
  correct() { if (!playClip("correct")) { tone(660, 0, 0.12, "triangle", 0.2); tone(880, 0.12, 0.25, "triangle", 0.2); } },
  wrong() { if (!playClip("wrong")) tone(160, 0, 0.45, "sawtooth", 0.12); },
  steal() { if (!playClip("steal")) { tone(440, 0, 0.12, "square", 0.12); tone(660, 0.1, 0.15, "square", 0.12); } },
  reveal() { tone(523, 0, 0.1, "triangle", 0.18); tone(659, 0.1, 0.1, "triangle", 0.18); tone(784, 0.2, 0.3, "triangle", 0.18); },
  // A beep for each of the last seconds, loud enough to hear over a noisy room.
  tick() { tone(1000, 0, 0.08, "square", 0.12); },
  timeUp() { tone(300, 0, 0.25, "square", 0.14); tone(300, 0.3, 0.25, "square", 0.14); tone(200, 0.6, 0.5, "square", 0.14); },
};

// --- answer countdown ------------------------------------------------------
// The server sends how many ms the current answerer has left; we count down
// locally and update every element made by timerHTML(). Pages may set
// answerTimer.onTick (each of the last TICK_SECONDS seconds) and answerTimer.onEnd.
const TICK_SECONDS = 5;
const answerTimer = { key: null, deadline: 0, total: 0, lastWhole: null, ended: false, onTick: null, onEnd: null };

function timerHTML() {
  return `<div class="timer" data-countdown hidden><div class="timer-fill"></div><span class="timer-num"></span></div>`;
}

// syncTimerFor runs the countdown for whichever mode is active: the current
// buzzer answerer, the open multiple-choice question, or the lock-in round.
function syncTimerFor(s) {
  if (isBuzzMode(s.mode)) syncTimer(s.buzzer.timer, `b:${s.buzzer.round}:${s.buzzer.current}`, s.at);
  else if (s.mode === "lockin") syncTimer(s.lockin.timer, `li:${s.lockin.round}`, s.at);
  else syncTimer(s.mc.timer, `mc:${s.mc.round}:${s.mc.timer.seq}`, s.at);
}

// 75 -> "1:15"; under a minute just the seconds.
function clockText(totalSeconds) {
  if (totalSeconds < 60) return String(totalSeconds);
  return `${Math.floor(totalSeconds / 60)}:${String(totalSeconds % 60).padStart(2, "0")}`;
}

// t is a timer view ({seconds, remainingMs}) that arrived at the time at; key identifies the turn.
function syncTimer(t, key, at) {
  if (!t || t.remainingMs == null) {
    answerTimer.key = null;
  } else {
    const deadline = at + t.remainingMs;
    // Keep the running clock for the same turn unless it drifted noticeably.
    if (key !== answerTimer.key || Math.abs(deadline - answerTimer.deadline) > 750) {
      if (key !== answerTimer.key) {
        answerTimer.ended = t.remainingMs <= 0; // don't replay "time's up" when joining late
        answerTimer.lastWhole = null;
      }
      answerTimer.key = key;
      answerTimer.deadline = deadline;
    }
    answerTimer.total = t.seconds * 1000;
  }
  tickTimer();
}

function tickTimer() {
  const running = answerTimer.key !== null;
  const left = running ? Math.max(0, answerTimer.deadline - performance.now()) : 0;
  $$("[data-countdown]").forEach((el) => {
    el.hidden = !running;
    if (!running) return;
    const frac = answerTimer.total ? left / answerTimer.total : 0;
    el.querySelector(".timer-fill").style.width = frac * 100 + "%";
    el.querySelector(".timer-num").textContent = left > 0 ? clockText(Math.ceil(left / 1000)) : "TIME'S UP!";
    el.classList.toggle("warn", frac <= 0.5);
    el.classList.toggle("urgent", left <= 3000);
    el.classList.toggle("up", left <= 0);
  });
  if (!running) return;
  const whole = Math.ceil(left / 1000);
  if (left > 0 && whole <= TICK_SECONDS && answerTimer.lastWhole !== null && whole !== answerTimer.lastWhole) answerTimer.onTick?.();
  answerTimer.lastWhole = whole;
  if (left <= 0 && !answerTimer.ended) {
    answerTimer.ended = true;
    answerTimer.onEnd?.();
  }
}
setInterval(tickTimer, 100);
