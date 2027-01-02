let code = (qs("code") || "").toUpperCase();
let token = code ? store.get("gs_player_" + code) : null;
let state = null;
let es = null;
// Optimistic local state so taps feel instant before the server echoes back.
let pendingBuzz = null; // {round, version}; version is the room's once the server took the buzz
let pendingAnswer = null;
let pendingLockIn = null; // {round, done} while a lock-in tap is on its way
let lockedInAt = 0; // when this phone last tapped "I'm done"
const UNDO_GRACE_MS = 1500; // ignore Undo this soon after, it's a stray second tap
// Avatar editor: what it shows, and whether that's ahead of the server.
let myAvatar = null;
let avatarDirty = false; // a colour is being dragged and isn't sent yet
let avatarSent = null; // the last look sent, until an update shows it: older ones can still come in
const canEditAvatar = (s) => s.mode === "lobby" || s.mode === "break";
let lastFinalShown = null;
const AV_ROWS = [["face", "Face"], ["hair", "Hair / hat"], ["eyes", "Eyes"], ["mouth", "Mouth"]];
setupAvatarEditor();

const show = (id) => ["joinView", "gameView", "endedView"].forEach((v) => ($("#" + v).hidden = v !== id));

if (token) startGame();
else showJoin();

function showJoin(msg) {
  show("joinView");
  $("#code").value = code;
  $("#joinErr").textContent = msg || "";
  (code ? $("#name") : $("#code")).focus();
}

$("#joinForm").onsubmit = async (e) => {
  e.preventDefault();
  const btn = $("#joinBtn");
  btn.disabled = true;
  $("#joinErr").textContent = "";
  try {
    const c = $("#code").value.trim().toUpperCase();
    const res = await api("/api/join", { code: c, name: $("#name").value, device: deviceId() });
    code = c;
    token = res.playerToken;
    store.set("gs_player_" + code, token);
    history.replaceState(null, "", "/play?code=" + code);
    startGame();
  } catch (err) {
    $("#joinErr").textContent = err.message;
  } finally {
    btn.disabled = false;
  }
};

function startGame() {
  show("gameView");
  $("#roomCode").textContent = code;
  if (es) es.close();
  es = connect({ code, role: "player", token }, onState, (ok) => $("#conn").classList.toggle("on", ok));
}

function playerAct(action, extra = {}) {
  return api("/api/player", { code, token, action, ...extra });
}

function onState(s) {
  if (s.error === "unauthorized" || s.reason === "notfound") {
    store.del("gs_player_" + code);
    token = null;
    return showJoin(s.reason === "notfound" ? "That room doesn't exist (anymore)." : "Please join again.");
  }
  if (s.ended) {
    store.del("gs_player_" + code);
    show("endedView");
    $("#endedTitle").textContent = s.reason === "kicked" ? "You were removed" : "Thanks for playing!";
    $("#endedMsg").textContent = s.reason === "kicked" ? "The host removed you from this room." : "The host has ended this room.";
    return;
  }
  const prev = state;
  state = s;
  if ((prev && prev.mc.round !== s.mc.round) || s.mc.mine === pendingAnswer) pendingAnswer = null;
  settleBuzz();
  const li = s.lockin;
  if (pendingLockIn && (li.round !== pendingLockIn.round || li.mine === pendingLockIn.done || !li.open)) pendingLockIn = null;
  render();
}

function render() {
  const s = state;
  $("#myName").textContent = s.me.name;
  $("#myAvatar").innerHTML = avatarSVG(s.me.avatar, 44);
  renderAvatarEditor(s);
  // Scores the host hides (or final places not announced yet) arrive as null.
  const hidden = s.me.score == null;
  $("#myScore").textContent = scoreText(s.me.score);
  $("#myRank").textContent = s.mode === "lobby" ? "Waiting room"
    : s.mode === "final" ? "Game over"
    : hidden ? "Scores are secret" : `Rank #${s.me.rank} of ${s.count}`;
  document.title = hidden ? s.me.name : `${s.me.name} · ${s.me.score} pts`;
  if (s.mode === "lobby") renderLobby(s);
  else if (isBuzzMode(s.mode)) renderBuzzer(s);
  else if (s.mode === "break") renderBreak(s);
  else if (s.mode === "final") renderFinal(s);
  else if (s.mode === "lockin") renderLockIn(s);
  else renderMC(s);
  syncTimerFor(s);
}

// Lock in: answer however the host says (paper, out loud), then tap "I'm done".
// The countdown ends early once everyone has. The clock is the big thing on
// screen; the button is a small one at the bottom.
function renderLockIn(s) {
  const li = s.lockin;
  const mine = pendingLockIn !== null && pendingLockIn.round === li.round ? pendingLockIn.done : li.mine;
  // Top: the running clock, or a big word saying why there isn't one.
  let top = "", sub, button = "", undo = false;
  if (!li.started) {
    top = "WAIT"; sub = "The host will start the countdown soon";
  } else if (li.open && mine) {
    sub = `Locked in · waiting for ${li.total - li.lockedIn} more`;
    // Where the button was: a plain label, so a second tap there does nothing.
    button = `<div class="li-locked" id="lockedBar">✓ Locked in</div>`;
    undo = true;
  } else if (li.open) {
    sub = "Tap the button when you've got your answer";
    button = `<button class="btn primary big block" id="doneBtn">I'm done</button>`;
  } else {
    top = li.ended === "all" ? "ALL IN" : li.ended === "time" ? "TIME'S UP" : "DONE";
    sub = li.ended === "all" ? "Everyone's locked in!" : li.ended === "time" ? "Time's up!" : "The host ended the countdown";
  }
  $("#stage").innerHTML = `<div class="li-phone">
      ${li.open ? timerHTML().replace('class="timer"', 'class="timer li-clock"') : `<div class="li-big" id="liBig">${top}</div>`}
      <div class="li-mid">
        <div class="status-line">${esc(sub)}</div>
        ${li.open ? `<div class="muted">${li.lockedIn} / ${li.total} locked in</div>` : ""}
        ${undo ? `<button class="li-undo" id="unlockBtn">Not done yet? Undo</button>` : ""}
      </div>
      <div class="li-bottom">${button}</div>
    </div>`;
  // "click", not "pointerdown": the tap has fully ended before the screen changes,
  // so its release can't land on anything drawn in the button's place.
  if ($("#doneBtn")) $("#doneBtn").onclick = () => setLockIn(true);
  if ($("#unlockBtn")) $("#unlockBtn").onclick = () => {
    if (performance.now() - lockedInAt < UNDO_GRACE_MS) return; // a double tap on "I'm done"
    setLockIn(false);
  };
}

function setLockIn(done) {
  const li = state && state.lockin;
  if (!li || state.mode !== "lockin" || !li.open) return;
  pendingLockIn = { round: li.round, done };
  if (done) lockedInAt = performance.now();
  if (navigator.vibrate) navigator.vibrate(done ? 60 : 20);
  render();
  playerAct("lockIn", { done }).catch((err) => {
    pendingLockIn = null;
    toast(err.message);
    render();
  });
}

function renderBuzzer(s) {
  const b = s.buzzer;
  const me = s.me.id;
  // Phones are sent only their own buzz and the one being answered; pos is the place in the queue.
  const mine = b.queue.find((q) => q.id === me);
  const cur = b.queue.find((q) => q.id === b.current);
  let cls, label, sub;

  if (mine) {
    if (mine.status === "correct") { cls = "win"; label = "✓"; sub = `${mine.steal ? "Stolen" : "Correct"}! +${mine.points}`; }
    else if (mine.status === "wrong") {
      cls = "wrong"; label = mine.timedOut ? "TIME" : "✗";
      sub = (mine.timedOut ? "Time's up!" : "Not this time") + (s.mode === "hard" ? " — you can buzz again next question" : "");
    }
    else if (b.current === me && mine.steal) { cls = "win"; label = "STEAL!"; sub = `Answer now to steal +${mine.points}!`; }
    else if (b.current === me && mine.pos === 1) { cls = "win"; label = "FIRST!"; sub = "You buzzed in first — answer now!"; }
    else if (b.current === me) { cls = "win"; label = "YOU'RE UP!"; sub = "Your turn — answer now!"; }
    else { cls = "queued"; label = "#" + mine.pos; sub = cur ? `${cur.name} is answering…` : "You're in the queue"; }
  } else if (pendingBuzz && pendingBuzz.round === b.round && b.open) {
    cls = "queued pressed"; label = "…"; sub = "Buzzing…";
  } else if (cur && b.currentStatus === "correct") {
    cls = "locked"; label = "DONE"; sub = `${cur.name} got it!`;
  } else if (!b.open) {
    cls = "locked"; label = "LOCKED"; sub = "Wait for the host to open the buzzers";
  } else if (s.mode === "hard" && !b.owner) {
    cls = "locked"; label = "LOCKED"; sub = "Waiting for the host to pick the round owner";
  } else if (s.mode === "hard" && cur && !b.currentStatus) {
    // The expert round has one buzzer: it frees up again only if they're wrong.
    cls = "locked"; label = "WAIT"; sub = `${cur.name} is answering — buzz if they get it wrong`;
  } else {
    cls = "armed"; label = "BUZZ!"; sub = cur ? `${cur.name} is answering — you can still buzz` : "Tap to buzz in";
  }

  // Expert round: tell everyone whose round it is and what a steal is worth.
  let banner = "";
  if (s.mode === "hard" && b.owner) {
    banner = b.owner === me
      ? `<div class="owner-line"><b>Your round</b> · Correct = +${b.ownerPoints}</div>`
      : `<div class="owner-line">${esc(b.ownerName)}'s round · buzz first to steal <b>+${b.stealPoints}</b></div>`;
  }

  $("#stage").innerHTML = `${banner}<button class="buzz ${cls}" id="buzzBtn" aria-label="Buzz">${label}</button>
    <div class="status-line">${esc(sub)}</div>${timerHTML()}`;
  if (cls === "armed") $("#buzzBtn").addEventListener("pointerdown", buzz);
}

function buzz(e) {
  if (e) e.preventDefault();
  const b = state && state.buzzer;
  if (!b || !isBuzzMode(state.mode) || !b.open || (pendingBuzz && pendingBuzz.round === b.round)) return;
  if (b.queue.some((q) => q.id === state.me.id)) return;
  const sent = pendingBuzz = { round: b.round, version: null };
  if (navigator.vibrate) navigator.vibrate(60);
  render();
  playerAct("buzz").then((res) => {
    sent.version = res.version;
    settleBuzz();
    render();
  }).catch((err) => {
    if (pendingBuzz === sent) pendingBuzz = null;
    toast(err.message);
    render();
  });
}

// The tap is settled once an update shows our buzz, or is new enough to but
// doesn't: in the expert round, somebody who was faster can take the buzzer over,
// and then we may buzz again.
function settleBuzz() {
  if (!pendingBuzz) return;
  const b = state.buzzer;
  const shown = b.queue.some((q) => q.id === state.me.id);
  const upToDate = pendingBuzz.version !== null && state.version >= pendingBuzz.version;
  if (b.round !== pendingBuzz.round || shown || upToDate) pendingBuzz = null;
}

document.addEventListener("keydown", (e) => {
  if (e.ctrlKey || e.metaKey || e.altKey) return; // Ctrl+C copies, it doesn't answer C
  if (e.code === "Space" && !e.target.matches("input") && state && isBuzzMode(state.mode)) buzz(e);
  if (e.code === "Space" && !e.target.matches("input") && state && state.mode === "lockin" && !state.lockin.mine) { e.preventDefault(); setLockIn(true); }
  if (state && state.mode === "mc" && !e.target.matches("input")) {
    const k = e.key.toUpperCase();
    if (state.mc.choices.includes(k)) answer(k);
  }
});

function renderMC(s) {
  const m = s.mc;
  if (!m.started) {
    $("#stage").innerHTML = `<div class="question">Get ready…</div><div class="muted">The host will start a question soon.</div>`;
    return;
  }
  const mine = pendingAnswer || m.mine;
  const lockedIn = m.oneShot && !!mine; // "one answer only": the first pick is final
  const canPick = m.open && !lockedIn;
  const listCls = m.correct ? "revealed" : !canPick ? "locked" : "";
  const buttons = m.choices.map((c) => {
    const classes = ["choice"];
    if (mine === c) classes.push("selected");
    if (m.correct === c) classes.push("is-correct");
    return `<button class="${classes.join(" ")}" data-choice="${c}" style="background:${choiceColor(c)}" ${canPick ? "" : "disabled"}>
      <span class="big">${c}</span></button>`;
  }).join("");

  let foot;
  if (m.correct) {
    foot = m.mine === m.correct
      ? `<div class="result good">Correct! +${s.points}</div>`
      : m.mine
        ? `<div class="result bad">Not quite — it was ${m.correct}${s.penalty ? ` (−${s.penalty})` : ""}</div>`
        : `<div class="result bad">No answer — it was ${m.correct}</div>`;
  } else if (lockedIn && m.open) {
    foot = `<div class="status-line">Locked in: <b>${mine}</b></div>`;
  } else if (m.open) {
    foot = `<div class="status-line">${mine ? `You picked <b>${mine}</b> — you can change it until answers lock`
      : m.oneShot ? "Pick your answer — <b>one try only</b>" : "Pick your answer"}</div>`;
  } else {
    foot = `<div class="status-line">Answers locked${mine ? ` — you picked <b>${mine}</b>` : ""}</div>`;
  }

  $("#stage").innerHTML = `<div class="choices ${listCls} n${m.choices.length}">${buttons}</div>${foot}${m.open ? timerHTML() : ""}`;
  $$("[data-choice]").forEach((btn) => (btn.onclick = () => answer(btn.dataset.choice)));
}

function answer(choice) {
  const m = state.mc;
  if (state.mode !== "mc" || !m.open) return;
  if (m.oneShot && (pendingAnswer || m.mine)) return; // first pick is final
  pendingAnswer = choice;
  if (navigator.vibrate) navigator.vibrate(30);
  render();
  playerAct("answer", { choice }).catch((err) => {
    pendingAnswer = null;
    toast(err.message);
    render();
  });
}

// --- avatar editor (waiting room and breaks only) --------------------------------

function setupAvatarEditor() {
  $("#avRows").innerHTML = AV_ROWS.map(([part, label]) => `
    <div class="av-row" data-part="${part}">
      <span class="av-label">${label}</span>
      <button class="btn small" type="button" data-step="-1" aria-label="Previous ${label}">‹</button>
      <span class="av-value"></span>
      <button class="btn small" type="button" data-step="1" aria-label="Next ${label}">›</button>
    </div>`).join("");
  $("#avRows").onclick = (e) => {
    const btn = e.target.closest("[data-step]");
    if (!btn || !myAvatar) return;
    const part = btn.closest("[data-part]").dataset.part;
    const opts = AVATAR_PARTS[part];
    const i = opts.findIndex(([id]) => id === myAvatar[part]);
    myAvatar[part] = opts[(i + +btn.dataset.step + opts.length) % opts.length][0];
    sendAvatar();
  };
  for (const [el, key] of [[$("#avSkin"), "skin"], [$("#avHairColor"), "hairColor"]]) {
    el.oninput = () => { avatarDirty = true; myAvatar[key] = el.value; drawAvatarEditor(); };
    el.onchange = () => { myAvatar[key] = el.value; sendAvatar(); };
  }
  $("#avRandom").onclick = () => { myAvatar = randomAvatarLook(); sendAvatar(); };
}

function sendAvatar() {
  avatarDirty = false;
  avatarSent = { ...myAvatar };
  drawAvatarEditor();
  playerAct("avatar", { avatar: avatarSent }).catch((err) => {
    toast(err.message);
    avatarSent = null;
    renderAvatarEditor(state); // back to the look the server has
  });
}

function renderAvatarEditor(s) {
  const on = canEditAvatar(s);
  $("#avatarEditor").hidden = !on;
  $("#gameView").classList.toggle("editing", on);
  if (!on) return;
  const look = s.me.avatar;
  if (avatarSent && Object.keys(look).every((k) => look[k] === avatarSent[k])) avatarSent = null;
  if (!myAvatar || (!avatarDirty && !avatarSent)) myAvatar = { ...look };
  drawAvatarEditor();
}

function drawAvatarEditor() {
  $("#avPreview").innerHTML = avatarSVG(myAvatar, 120);
  for (const [part] of AV_ROWS) {
    const opt = AVATAR_PARTS[part].find(([id]) => id === myAvatar[part]);
    $(`[data-part="${part}"] .av-value`).textContent = opt ? opt[1] : "";
  }
  if (document.activeElement !== $("#avSkin")) $("#avSkin").value = myAvatar.skin;
  if (document.activeElement !== $("#avHairColor")) $("#avHairColor").value = myAvatar.hairColor;
}

// Lobby: the waiting room until the host starts the game.
function renderLobby(s) {
  $("#stage").innerHTML = `<div class="question">You're in!</div>
    <div class="status-line">Waiting for the host to start the game</div>
    <ul class="lobby-names">${s.players.map((p) => `<li>${avatarSVG(p.avatar, 28)}${esc(p.name)}</li>`).join("")}</ul>`;
}

// Final results: your place once the host announces it, and the places announced so far.
// Until then every phone says the same thing, so nobody learns they're in the top 3.
function renderFinal(s) {
  const f = s.final;
  const mine = f.places.find((p) => p.id === s.me.id);
  if (mine && lastFinalShown === false && navigator.vibrate) navigator.vibrate(mine.rank === 1 ? [80, 60, 80, 60, 200] : 60);
  lastFinalShown = !!mine;
  let headline;
  if (!mine) headline = `<div class="question">The results are in…</div><div class="status-line">Watch the screen!</div>`;
  else if (mine.rank === 1) headline = `<div class="question final-me">🏆 You won!</div><div class="status-line">${mine.score} points</div>`;
  else headline = `<div class="question final-me">You finished ${ordinal(mine.rank)}</div><div class="status-line">${mine.score} points · thanks for playing!</div>`;
  $("#stage").innerHTML = `<div class="break-title">Final results</div>${headline}
    ${f.places.length ? `<ol class="break-board small">${f.places.map((p) => `
      <li class="${p.id === s.me.id ? "me" : ""}">
        <span class="rank">${p.rank}</span>${avatarSVG(p.avatar, 30)}<span class="nm">${esc(p.name)}</span><span class="sc">${p.score}</span>
      </li>`).join("")}</ol>` : ""}`;
}

// Break: your standing plus everyone's scores (names only while scores are hidden).
function renderBreak(s) {
  if (s.hideScores) {
    $("#stage").innerHTML = `<div class="break-title">Break time</div>
      <div class="status-line">Scores are secret until the final results</div>
      <ul class="lobby-names">${s.players.map((p) => `<li>${avatarSVG(p.avatar, 28)}${esc(p.name)}</li>`).join("")}</ul>`;
    return;
  }
  const rows = standings(s.players);
  const me = rows.find((p) => p.id === s.me.id);
  $("#stage").innerHTML = `<div class="break-title">Break time</div>
    <div class="status-line">You're <b>#${me.rank}</b> of ${rows.length} with <b>${me.score}</b> points</div>
    <ol class="break-board small">${rows.map((p) => `
      <li class="${p.id === s.me.id ? "me" : ""}">
        <span class="rank">${p.rank}</span>${avatarSVG(p.avatar, 30)}<span class="nm">${esc(p.name)}</span><span class="sc">${p.score}</span>
      </li>`).join("")}</ol>`;
}
