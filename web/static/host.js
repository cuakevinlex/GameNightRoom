const code = (qs("code") || "").toUpperCase();
const token = code && store.get("gs_host_" + code);
let state = null;
let lastBuzzKey = null;
const SCORE_STEP = 5; // the per-player −/+ buttons
const QUICK_ADDS = [1, 2, 3, 4]; // extra per-player buttons for small awards (no minus ones)

// A question is under way: someone has buzzed and nobody is marked correct yet,
// or a multiple-choice question has started but isn't revealed. The server
// refuses timer and round-owner changes while this is true.
function questionLive(s) {
  const b = s.buzzer;
  if (isBuzzMode(s.mode)) return b.queue.length > 0 && b.currentStatus !== "correct";
  return s.mode === "mc" && s.mc.started && !s.mc.correct;
}

const act = (action, extra = {}) =>
  api("/api/host", { code, token, action, ...extra }).catch((e) => toast(e.message));

if (!code || !token) {
  $("#notHost").hidden = false;
} else {
  start();
}

function start() {
  $("#app").hidden = false;
  $("#code").textContent = code;
  document.title = `Host ${code} · Game Night Room`;
  joinBase().then((base) => {
    const url = joinUrl(base, code);
    $("#joinLink").href = url;
    $("#joinLink").textContent = `${base.replace(/^https?:\/\//, "")}/play`;
    renderQR($("#qr"), url);
  });
  $("#displayLink").href = "/display?code=" + code;
  store.set("gs_last_host", code);

  connect({ code, role: "host", token }, onState, (ok) => {
    $("#conn").innerHTML = ok ? '<span class="dot on"></span> Live' : '<span class="dot"></span> Reconnecting…';
  });

  document.addEventListener("pointerdown", unlockAudio, { once: true });

  $$(".tabs .btn").forEach((b) => (b.onclick = () => act("setMode", { mode: b.dataset.mode })));
  // lobby
  $("#startGame").onclick = () => act("startGame");
  const savePoints = () => act("setPoints", { points: $("#points").value, penalty: $("#penalty").value });
  $("#points").onchange = savePoints;
  $("#penalty").onchange = savePoints;
  const saveTimer = () => act("setTimer", { seconds: $("#answerSeconds").value, auto: $("#autoWrong").checked });
  $("#answerSeconds").onchange = saveTimer;
  $("#autoWrong").onchange = saveTimer;
  $("#ownerSelect").onchange = () => act("setOwner", { playerId: $("#ownerSelect").value });
  const saveHard = () => act("setHardPoints", {
    ownerPoints: $("#ownerPoints").value, stealPoints: $("#stealPoints").value, penalty: $("#hardPenalty").value,
  });
  $("#ownerPoints").onchange = saveHard;
  $("#stealPoints").onchange = saveHard;
  $("#hardPenalty").onchange = saveHard;
  answerTimer.onTick = sounds.tick;
  answerTimer.onEnd = sounds.timeUp;

  // buzzer
  $("#buzzReset").onclick = () => act("buzzReset");
  $("#buzzToggle").onclick = () => act("buzzSetOpen", { open: !state.buzzer.open });
  $("#buzzCorrect").onclick = () => judge("buzzCorrect");
  $("#buzzWrong").onclick = () => judge("buzzWrong");

  // multiple choice
  // The slider picks how many choices the next question has (A–B up to A–G);
  // remembered in this browser between questions.
  const slider = $("#mcChoices");
  slider.value = store.get("gs_mc_choices") || 4;
  const showChoices = () => {
    const letters = CHOICES.slice(0, +slider.value);
    $("#mcChoicesLabel").textContent = `A – ${letters[letters.length - 1]}`;
    $("#mcChoicesPreview").innerHTML = letters.map((c) => `<span class="letter" style="background:${choiceColor(c)}">${c}</span>`).join("");
  };
  slider.oninput = () => { showChoices(); store.set("gs_mc_choices", slider.value); };
  showChoices();
  $("#mcStart").onclick = () => act("mcStart", { choices: +slider.value });
  $("#mcToggle").onclick = () => act("mcSetOpen", { open: !state.mc.open });
  $("#mcOneShot").onchange = () => act("mcSetOneShot", { oneShot: $("#mcOneShot").checked });
  $("#revealRow").onclick = (e) => {
    const b = e.target.closest("[data-reveal]");
    if (!b) return;
    const letter = b.dataset.reveal, was = state.mc.correct;
    if (was && !confirm(`Change the answer from ${was} to ${letter}?\nThe points for this question are taken back and given again.`)) return;
    act("mcReveal", { correct: letter });
  };

  // lock in
  const saveLockInSeconds = (secs) => act("lockInSetSeconds", { seconds: secs });
  $("#liSeconds").onchange = () => saveLockInSeconds($("#liSeconds").value);
  $("#liPresets").onclick = (e) => {
    const b = e.target.closest("[data-secs]");
    if (b) saveLockInSeconds(+b.dataset.secs);
  };
  $("#liStart").onclick = () => act("lockInStart");
  $("#liEnd").onclick = () => act("lockInEnd");

  $("#lockBtn").onclick = () => act("setLocked", { locked: !state.locked });

  // final results
  $("#finalNext").onclick = () => act("finalReveal");
  $("#finalAll").onclick = () => act("finalReveal", { all: true });
  $("#hideScores").onchange = () => act("setHideScores", { hide: $("#hideScores").checked });

  // players
  $("#resetScores").onclick = () => {
    if (confirm("Reset every player's score to 0?")) act("resetScores");
  };
  $("#pointLog").onclick = (e) => {
    const btn = e.target.closest("[data-undo]");
    if (!btn) return;
    const entry = state.log.find((x) => x.id === +btn.dataset.undo);
    if (entry && confirm(`Undo ${signed(entry.delta)} for ${entry.name}?\n(${entry.reason})`)) {
      act("undoPoints", { entryId: entry.id });
    }
  };
  $("#bannedList").onclick = (e) => {
    const b = e.target.closest("[data-unban]");
    if (b) act("unban", { banId: +b.dataset.unban });
  };
  $("#logCsv").onclick = exportCsv;

  $("#playerList").onclick = (e) => {
    const el = e.target.closest("[data-act]");
    if (!el) return;
    const pid = el.closest("li").dataset.id;
    const p = state.players.find((x) => x.id === pid);
    if (!p) return;
    const step = SCORE_STEP;
    switch (el.dataset.act) {
      case "plus": act("adjustScore", { playerId: pid, delta: step }); break;
      case "add": act("adjustScore", { playerId: pid, delta: +el.dataset.n }); break;
      case "minus": act("adjustScore", { playerId: pid, delta: -step }); break;
      case "set": {
        const v = prompt(`Set score for ${p.name}:`, p.score);
        if (v !== null && v.trim() !== "" && !isNaN(+v)) act("setScore", { playerId: pid, score: Math.round(+v) });
        break;
      }
      case "owner":
        act("setOwner", { playerId: state.buzzer.owner === pid ? "" : pid });
        break;
      case "kick":
        if (confirm(`Remove ${p.name} from the room?\nThey won't be able to join again unless you let them back in.`)) act("kick", { playerId: pid });
        break;
    }
  };

  $("#endBtn").onclick = () => {
    if (confirm("End this room for everyone? Scores will be lost.")) act("endRoom");
  };

  document.addEventListener("keydown", (e) => {
    if (!state || e.target.matches("input, textarea") || e.metaKey || e.ctrlKey || e.altKey) return;
    if (!isBuzzMode(state.mode)) return;
    const shortcut = {
      r: () => act("buzzReset"),
      c: () => judge("buzzCorrect"),
      w: () => judge("buzzWrong"),
    }[e.key.toLowerCase()];
    if (!shortcut) return;
    e.preventDefault(); // in the owner dropdown, a letter would also pick the next name starting with it
    shortcut();
  });
}

function judge(action) {
  const b = state && state.buzzer;
  if (!b || !b.current || b.currentStatus) return;
  if (action === "buzzCorrect") sounds.correct(); else sounds.wrong();
  act(action, { playerId: b.current });
}

function onState(s) {
  if (s.error === "unauthorized" || s.ended) {
    $("#app").hidden = true;
    $("#notHost").hidden = false;
    $("#notHost h1").textContent = s.ended ? "Room ended" : "Not the host";
    $("#notHostMsg").textContent = s.ended
      ? "This room has been closed (or the server restarted)."
      : "This browser didn't create this room, so it can't control it.";
    store.del("gs_host_" + code);
    return;
  }
  if (s.kind === "scoreboard") { location.replace("/scoreboard?code=" + code); return; }
  state = s;
  const lobby = s.mode === "lobby";
  renderLobby(s);
  $(".tabs").hidden = lobby;
  $$(".tabs .btn").forEach((b) => b.classList.toggle("active", b.dataset.mode === s.mode));
  $("#buzzerPanel").hidden = !isBuzzMode(s.mode);
  $("#hardBox").hidden = s.mode !== "hard";
  renderHardBox(s);
  $("#mcPanel").hidden = s.mode !== "mc";
  $("#lockinPanel").hidden = s.mode !== "lockin";
  $("#breakPanel").hidden = s.mode !== "break";
  // The points / answer-time row; lock in has its own time setting and no points.
  $(".settings").hidden = s.mode === "break" || s.mode === "final" || s.mode === "lockin" || lobby;
  $("#hideScores").checked = s.hideScores;
  $("#lockBtn").textContent = s.locked ? "🔒 Locked: unlock room" : "Lock room";
  $("#lockBtn").classList.toggle("primary", s.locked);
  $("#qr").classList.toggle("is-locked", s.locked);
  renderFinal(s);
  if (document.activeElement !== $("#points")) $("#points").value = s.points;
  if (document.activeElement !== $("#penalty")) $("#penalty").value = s.penalty;
  if (document.activeElement !== $("#answerSeconds")) $("#answerSeconds").value = s.buzzer.timer.seconds;
  $("#autoWrong").checked = s.buzzer.timer.auto;
  const live = questionLive(s);
  const timerHint = live ? "Locked during a question: reset the buzzers or reveal the answer first" : "";
  for (const el of [$("#answerSeconds"), $("#autoWrong")]) {
    const label = el.closest("label");
    label.dataset.title ??= label.title; // remember the normal tooltip
    el.disabled = live;
    label.title = timerHint || label.dataset.title;
  }
  $("#mcOneShot").checked = s.mc.oneShot;
  renderBuzzer(s);
  renderMC(s);
  renderLockIn(s);
  renderPlayers(s);
  renderBanned(s);
  renderLog(s);
  syncTimerFor(s);
}

// Lobby: the waiting room before the game starts.
function renderLobby(s) {
  const lobby = s.mode === "lobby";
  $("#lobbyPanel").hidden = !lobby;
  if (!lobby) return;
  const joined = s.players.length;
  $("#lobbyHint").textContent = joined
    ? `${joined} ${joined === 1 ? "player has" : "players have"} joined. Start the game when everyone's in, then pick a mode: Buzzer, Expert round, Multiple choice or Lock in.`
    : "Contestants join with the room code or QR. Start the game once everyone's in.";
  $("#startGame").disabled = !joined;
  if (s.locked) $("#lobbyHint").textContent += " The room is locked, so nobody else can join.";
}

// Final results: the standings, and the button that announces the next podium place.
function renderFinal(s) {
  $("#finalPanel").hidden = s.mode !== "final";
  if (s.mode !== "final") return;
  const f = s.final;
  const done = f.done;
  const podiumOut = !done && f.next == null; // a correction moved the last hidden player off the podium
  $("#finalHint").textContent = !f.places.length ? "Nobody is playing."
    : done ? "All places are announced. Congratulations to the winners!"
    : podiumOut ? "The podium is announced. Reveal everyone below it when you're ready."
    : `Announce the podium one place at a time (${f.shown} of ${f.steps} done). Everyone below 3rd appears after the winner.`;
  $("#finalNext").textContent = done ? "All announced" : podiumOut ? "Reveal the rest" : f.next === 1 ? "Reveal the winner" : `Reveal ${ordinal(f.next)} place`;
  $("#finalNext").disabled = done;
  $("#finalAll").disabled = done;
  $("#finalList").innerHTML = f.places.map((p) => `
    <li class="${p.revealed ? "" : "hidden-place"} ${p.rank === 1 ? "first" : ""}">
      <span class="rank">${ordinal(p.rank)}</span>${avatarSVG(p.avatar, 30)}<span class="nm">${esc(p.name)}</span>
      <span class="state">${p.revealed ? "on screen" : "not revealed yet"}</span>
      <span class="sc">${p.score}</span>
    </li>`).join("");
}

function renderBuzzer(s) {
  const b = s.buzzer;
  $("#buzzStatus").innerHTML = b.open
    ? '<span class="pill live">Buzzers open</span>'
    : '<span class="pill locked">Buzzers locked</span>';
  $("#buzzToggle").textContent = b.open ? "Lock buzzers" : "Open buzzers";

  const cur = b.queue.find((q) => q.id === b.current);
  const card = $("#buzzCurrent");
  card.className = "current-card" + (cur ? " has" : "") + (b.currentStatus === "correct" ? " correct" : "");
  if (cur) {
    let label = b.currentStatus === "correct" ? "Correct!" : "Answering now";
    if (s.mode === "hard" && b.owner) label = (cur.steal ? "Steal · " : "Round owner · ") + label;
    card.innerHTML = `<div class="label">${label}</div>
      <div class="who">${esc(cur.name)}</div>${timerHTML()}`;
  } else if (b.queue.length) {
    card.innerHTML = s.mode === "hard"
      ? `<div class="label">Wrong — buzzer open for everyone else</div><div class="who muted">Waiting…</div>`
      : `<div class="label">Everyone who buzzed was wrong</div><div class="who muted">Waiting…</div>`;
  } else if (s.mode === "hard" && !b.owner) {
    card.innerHTML = `<div class="label">Buzzers stay locked until a round owner is picked</div><div class="who muted">Pick an owner</div>`;
  } else {
    card.innerHTML = `<div class="label">${b.open ? "Waiting for a buzz…" : "Open the buzzers to start"}</div><div class="who muted">—</div>`;
  }
  const judgeable = !!cur && !b.currentStatus;
  $("#buzzCorrect").disabled = !judgeable;
  $("#buzzWrong").disabled = !judgeable;
  $("#buzzCorrect").innerHTML = `✓ Correct +${cur ? cur.points : s.points} <span class="kbd">C</span>`;
  const pen = b.wrongPenalty;
  $("#buzzWrong").innerHTML = `✗ Wrong${pen ? " −" + pen : ""}, next <span class="kbd">W</span>`;

  $("#buzzQueue").innerHTML = b.queue
    .map((q, i) => `<li class="${q.status || ""}">
        <span class="pos">#${i + 1}</span><span>${esc(q.name)}</span>
        ${q.steal ? '<span class="tag steal">STEAL</span>' : ""}
        ${q.status === "correct" ? "✓" : q.status === "wrong" ? (q.timedOut ? "time's up" : "✗") : ""}
        <span class="t">${i === 0 ? "first" : "+" + (q.ms / 1000).toFixed(3) + "s"}</span></li>`)
    .join("");

  // Sound when a new first buzz arrives (the steal sound if a non-owner beat the owner).
  // In the expert round people buzz one at a time, so announce each new buzz.
  const first = s.mode === "hard" ? b.queue[b.queue.length - 1] : b.queue[0];
  const key = first ? b.round + ":" + first.id : null;
  if (key && key !== lastBuzzKey && isBuzzMode(s.mode)) first.steal ? sounds.steal() : sounds.buzz();
  lastBuzzKey = key;

}

function renderHardBox(s) {
  const b = s.buzzer;
  const sel = $("#ownerSelect");
  if (document.activeElement !== sel) {
    sel.innerHTML = `<option value="">— pick a player —</option>` +
      s.players.map((p) => `<option value="${p.id}">${esc(p.name)}</option>`).join("");
    sel.value = b.owner || "";
  }
  const ownerLocked = s.mode === "hard" && questionLive(s);
  sel.disabled = ownerLocked;
  sel.title = ownerLocked ? "Locked during a round: reset the buzzers first" : "";
  if (document.activeElement !== $("#ownerPoints")) $("#ownerPoints").value = b.ownerPoints;
  if (document.activeElement !== $("#stealPoints")) $("#stealPoints").value = b.stealPoints;
  if (document.activeElement !== $("#hardPenalty")) $("#hardPenalty").value = b.hardPenalty;
}

function renderMC(s) {
  const m = s.mc;
  $("#mcStatus").innerHTML = !m.started
    ? '<span class="pill">No question yet</span>'
    : m.correct
      ? `<span class="pill">Revealed: ${m.correct}</span>`
      : m.open
        ? '<span class="pill live">Answers open</span>'
        : '<span class="pill locked">Answers locked</span>';
  $("#mcAnswered").textContent = m.started ? `${m.answered} / ${m.total} answered` : "";
  $("#revealHint").textContent = m.correct
    ? "Wrong letter? Reveal another one, and this question is scored again:"
    : `Reveal the correct answer (+${s.points} for right picks${s.penalty ? `, −${s.penalty} for wrong picks` : ""}):`;
  $("#mcToggle").hidden = !m.started || !!m.correct;
  $("#mcToggle").textContent = m.open ? "Lock answers" : "Reopen answers";
  $("#mcStart").textContent = m.started ? "Start next question" : "Start question";

  const total = Math.max(1, m.answered);
  $("#mcBars").innerHTML = m.started
    ? m.choices.map((c) => {
        const n = m.counts[c] || 0;
        return `<div class="bar ${m.correct === c ? "correct" : ""}">
          <span class="letter" style="background:${choiceColor(c)}">${c}</span>
          <div class="track"><div class="fill" style="width:${(n / total) * 100}%;background:${choiceColor(c)}"></div></div>
          <span class="n">${n}</span></div>`;
      }).join("")
    : "";
  // One reveal button per letter of the current question.
  const revealKey = m.started ? m.choices.join("") : "";
  if ($("#revealRow").dataset.key !== revealKey) {
    $("#revealRow").dataset.key = revealKey;
    $("#revealRow").innerHTML = (m.started ? m.choices : []).map(
      (c) => `<button class="btn" data-reveal="${c}" style="background:${choiceColor(c)};border-color:transparent;color:#fff">Reveal ${c}</button>`
    ).join("");
  }
  $$("[data-reveal]").forEach((b) => (b.disabled = b.dataset.reveal === m.correct));
}

// Lock in: the countdown, and who we're still waiting for.
let lastLockInDone = null;
function renderLockIn(s) {
  const li = s.lockin;
  if (document.activeElement !== $("#liSeconds")) $("#liSeconds").value = li.seconds;
  $("#liSecondsText").textContent = li.seconds >= 60 ? `(${clockText(li.seconds)})` : "";
  const running = li.open;
  $("#liSeconds").disabled = running;
  $("#liSeconds").closest("label").title = running ? "Locked while the countdown runs: end it first" : "15 seconds to 10 minutes";
  $$("#liPresets [data-secs]").forEach((b) => {
    b.disabled = running;
    b.classList.toggle("primary", +b.dataset.secs === li.seconds);
  });
  $("#liStart").textContent = li.started ? "Start next question" : "Start countdown";
  $("#liStart").disabled = running;
  $("#liEnd").disabled = !running;
  const ended = { all: "Everyone's locked in!", time: "Time's up", host: "Ended" }[li.ended] || "Ended";
  $("#liStatus").innerHTML = running ? '<span class="pill live">Counting down</span>'
    : li.started ? `<span class="pill">${ended}</span>` : '<span class="pill">Not started</span>';
  $("#liCount").textContent = li.started ? `${li.lockedIn} / ${li.total} locked in` : "";
  const done = new Set(li.done);
  $("#liList").innerHTML = li.started ? s.players.map((p) => `
    <li class="${done.has(p.id) ? "done" : ""}">${avatarSVG(p.avatar, 26)}<span class="nm">${esc(p.name)}</span>
      <span class="st">${done.has(p.id) ? "✓ done" : running ? "thinking…" : "—"}</span></li>`).join("") : "";

  // A chime when a round ends early because everyone is done (not on page load).
  const key = li.ended === "all" ? li.round : 0;
  if (lastLockInDone !== null && key && key !== lastLockInDone) sounds.reveal();
  lastLockInDone = key;
}

function renderPlayers(s) {
  $("#pcount").textContent = s.players.length;
  $("#noPlayers").hidden = s.players.length > 0;
  const step = SCORE_STEP;
  const buzzPos = {};
  s.buzzer.queue.forEach((q) => (buzzPos[q.id] = q.pos));
  $("#playerList").classList.toggle("two-line", s.mode === "hard"); // "Set owner" leaves no space for the score buttons
  $("#playerList").innerHTML = s.players
    .map((p) => {
      let tag = "";
      if (s.mode === "lockin" && s.lockin.done.includes(p.id)) {
        tag = `<span class="tag" style="background:var(--good);color:#04140a">✓</span>`;
      } else if (s.mode === "mc" && s.mc.answers[p.id]) {
        const a = s.mc.answers[p.id];
        tag = `<span class="tag" style="background:var(--${a.toLowerCase()})">${a}</span>`;
      } else if (isBuzzMode(s.mode) && buzzPos[p.id]) {
        tag = `<span class="tag" style="background:var(--gold);color:#1a1400">#${buzzPos[p.id]}</span>`;
      }
      const hard = s.mode === "hard";
      const isOwner = hard && s.buzzer.owner === p.id;
      const ownerLocked = hard && questionLive(s);
      const ownerBtn = hard && !isOwner
        ? `<button class="btn small ${isOwner ? "primary" : "ghost"}" data-act="owner" ${ownerLocked ? "disabled" : ""}
            title="${ownerLocked ? "Locked during a round: reset the buzzers first" : isOwner ? "Owns this round" : "Make round owner"}">Set owner</button>`
        : "";
      const kickLocked = isOwner && ownerLocked;
      return `<li data-id="${p.id}">
        <span class="dot ${p.online ? "on" : ""}" title="${p.online ? "Connected" : "Disconnected"}"></span>
        ${avatarSVG(p.avatar, 30)}
        <span class="pname"><span class="name" title="${esc(p.name)}">${esc(p.name)}</span>${isOwner ? '<span class="tag owner">OWNER</span>' : ""}${tag}</span>
        ${ownerBtn}
        <span class="score" data-act="set" title="Click to set score">${p.score}</span>
        <span class="pbtns">
          <button class="btn small bad" data-act="minus" title="−${step}">−${step}</button>
          ${QUICK_ADDS.map((n) => `<button class="btn small good quick" data-act="add" data-n="${n}" title="+${n}">+${n}</button>`).join("")}
          <button class="btn small good" data-act="plus" title="+${step}">+${step}</button>
          <button class="btn small ghost" data-act="kick" ${kickLocked ? 'disabled title="Reset the buzzers before removing the round owner"' : 'title="Remove player"'}>✕</button>
        </span>
      </li>`;
    })
    .join("");
}

// Removed contestants: they can't rejoin until the host lets them back in.
function renderBanned(s) {
  $("#bannedBox").hidden = !s.banned.length;
  $("#bannedList").innerHTML = s.banned.map((b) => `
    <li><span class="name">${esc(b.name)}</span>
      <button class="btn small ghost" data-unban="${b.id}" title="Let ${esc(b.name)} join again">Let back in</button></li>`).join("");
}

// --- point log ------------------------------------------------------------------

const LOG_SHOWN = 200; // the CSV has everything; the panel shows the latest

function renderLog(s) {
  $("#noLog").hidden = s.log.length > 0;
  $("#pointLog").innerHTML = s.log.slice(0, LOG_SHOWN).map((e) => `
    <li class="${e.undone ? "undone" : ""}">
      <span class="when">${clock(e.at)}</span>
      <span class="name">${esc(e.name)}</span>
      <span class="delta ${e.delta > 0 ? "up" : "down"}">${signed(e.delta)}</span>
      <span class="total" title="Score after this change">→ ${e.total}</span>
      ${e.undone || e.undoOf ? "" : `<button class="btn small ghost" data-undo="${e.id}" title="Undo this change">Undo</button>`}
      <span class="why">${esc(e.reason)}</span>
    </li>`).join("");
}

function exportCsv() {
  const rows = [["time", "player", "change", "total", "reason", "undone"]]
    .concat([...state.log].reverse().map((e) => [new Date(e.at).toISOString(), e.name, e.delta, e.total, e.reason, e.undone ? "yes" : ""]));
  downloadCsv(`points-${code}.csv`, rows);
}
