const code = (qs("code") || "").toUpperCase();
let lastBuzzKey = null;
let lastStageKey = null;
let lastStageShape = null;
let lastBoard = null;
let fittedStage = null;
let fittedBoard = null;
let lastReveal = null;
let lastJudged = null;
let lastWrong = null;
let lastFinal = null;

if (!code) {
  $("#pick").hidden = false;
  $("#pickForm").onsubmit = (e) => {
    e.preventDefault();
    location.href = "/display?code=" + encodeURIComponent($("#pcode").value.trim().toUpperCase());
  };
} else {
  $("#screen").hidden = false;
  $("#code").textContent = code;
  joinBase().then((base) => {
    $("#joinHost").textContent = `${base.replace(/^https?:\/\//, "")}/play`;
    renderQR($("#qr"), joinUrl(base, code));
  });
  document.title = `Room ${code} · Presenter`;

  // Browsers block audio until someone clicks the page once.
  $("#soundBtn").hidden = false;
  $("#soundBtn").onclick = () => {
    unlockAudio();
    $("#soundBtn").hidden = true;
  };
  document.addEventListener("pointerdown", () => { unlockAudio(); $("#soundBtn").hidden = true; }, { once: true });

  // Point history starts collapsed; click its heading or press H to show it. Remembered per screen.
  const hist = $("#historyBox");
  hist.open = store.get("gs_display_history") === "shown";
  hist.addEventListener("toggle", () => store.set("gs_display_history", hist.open ? "shown" : "hidden"));
  document.addEventListener("keydown", (e) => {
    if (e.key.toLowerCase() === "h" && !e.ctrlKey && !e.metaKey && !e.altKey) hist.open = !hist.open;
  });

  answerTimer.onTick = sounds.tick;
  answerTimer.onEnd = sounds.timeUp;
  connect({ code, role: "display" }, onState);

  // The space changes with the window, the header (QR code, room locked) and the mode.
  const sizes = new ResizeObserver(fitAll);
  sizes.observe($("#stage"));
  sizes.observe($(".board"));
  document.fonts.addEventListener("loadingdone", fitAll);
}

function onState(s) {
  if (s.ended) {
    $("#screen").hidden = true;
    $("#pick").hidden = false;
    $("#pickErr").textContent = s.reason === "notfound" ? `Room ${code} wasn't found.` : "This room has ended.";
    $("#pickForm").onsubmit = (e) => {
      e.preventDefault();
      location.href = "/display?code=" + encodeURIComponent($("#pcode").value.trim().toUpperCase());
    };
    return;
  }
  const sb = s.kind === "scoreboard";
  // Break, the waiting room, the final results and scoreboard rooms use the whole screen (no side scoreboard).
  $("#screen").classList.toggle("full-stage", sb || s.mode === "break" || s.mode === "lobby" || s.mode === "final");
  $(".joinbox").hidden = sb || s.locked; // nobody joins a scoreboard room, or a locked one
  $("#lockedBox").hidden = sb || !s.locked;
  if (sb) {
    renderScoreboard(s);
  } else {
    if (s.mode === "lobby") renderLobby(s);
    else if (isBuzzMode(s.mode)) renderBuzzer(s);
    else if (s.mode === "break") renderBreak(s);
    else if (s.mode === "final") renderFinal(s);
    else if (s.mode === "lockin") renderLockIn(s);
    else renderMC(s);
    renderBoard(s);
    renderHistory(s.log || []);
    syncTimerFor(s);
  }
  // Fitting takes a slow TV some effort, so only when the size of something may have changed.
  const stage = [lastStageShape, answerTimer.key !== null].join();
  const board = [lastBoard, $("#historyBox").hidden].join();
  if (stage !== fittedStage) fitStage();
  if (board !== fittedBoard) fitBoard();
  fittedStage = stage;
  fittedBoard = board;
}

// Recent score changes, newest first (the server sends only the latest few).
function renderHistory(log) {
  $("#historyBox").hidden = log.length === 0;
  $("#history").innerHTML = log.map((e) => `
    <li class="${e.undone ? "undone" : ""}">
      <span class="name">${esc(e.name)}</span>
      <span class="delta ${e.delta > 0 ? "up" : "down"}">${signed(e.delta)}</span>
      <span class="total">→ ${e.total}</span>
      <span class="why">${esc(e.reason)}</span>
    </li>`).join("");
}

// Only replace stage HTML (and replay the pop animation) when something visible changed.
// shape is the part of it that its size depends on. Views that change with every tap pass
// it, so that they aren't fitted to the screen again each time.
function setStage(key, html, shape = key) {
  lastStageShape = shape;
  if (key === lastStageKey) return;
  lastStageKey = key;
  $("#stageBody").innerHTML = html;
}

// --- fitting it all on screen ---------------------------------------------------
// Nobody can scroll a TV. When something is too tall for its space, it first gets
// the full width, with long lists in columns ("packed" in style.css), and then
// it's made smaller until everything is visible.
const MIN_ZOOM = 0.3;
const tvLayout = matchMedia("(min-width: 761px)"); // narrower screens scroll instead

// lists are the ones in el (or el itself) that may be split into columns.
function fit(el, lists, fits) {
  el.style.zoom = "";
  el.classList.remove("packed");
  for (const list of lists) list.style.columnWidth = ""; // or it would still be in columns below
  if (!tvLayout.matches || fits()) return;
  el.classList.add("packed");
  for (const list of lists) {
    // A column is as wide as the longest row, so names stay whole. One very long name can't squeeze the rest.
    list.style.columnWidth = "auto";
    list.style.width = "max-content";
    const longest = list.offsetWidth;
    list.style.width = "";
    list.style.columnWidth = Math.min(longest, 16 * parseFloat(getComputedStyle(list.firstElementChild || list).fontSize)) + "px";
  }
  let lo = MIN_ZOOM * 50, hi = 50; // find the largest zoom that fits, in steps of 2%
  while (lo < hi) {
    const mid = Math.ceil((lo + hi) / 2);
    el.style.zoom = mid / 50;
    if (fits()) lo = mid;
    else hi = mid - 1;
  }
  el.style.zoom = lo / 50;
}

function fitAll() {
  fitStage();
  fitBoard();
}

function fitStage() {
  const stage = $("#stage");
  fit($("#stageBody"), $$(".break-board, .final-rest", stage), () =>
    stage.scrollHeight <= stage.clientHeight + 1 && stage.scrollWidth <= stage.clientWidth + 1);
}

// The side scoreboard gets the panel, less its heading and the point history's.
// An opened history isn't counted: that's for someone with a mouse, who can scroll.
function fitBoard() {
  const panel = $(".board"), box = $("#boardBox"), board = $("#board"), hist = $("#historyBox");
  if (!panel.clientHeight || !board.children.length) return; // not on screen in this mode
  const rect = box.getBoundingClientRect();
  const above = rect.top - panel.getBoundingClientRect().top + panel.scrollTop;
  const below = (hist.hidden ? 0 : $("summary", hist).getBoundingClientRect().bottom - rect.bottom) + parseFloat(getComputedStyle(panel).paddingBottom);
  fit(board, [board], () => box.offsetHeight <= panel.clientHeight - above - below);
}

function renderBuzzer(s) {
  const b = s.buzzer;
  const cur = b.queue.find((q) => q.id === b.current);

  // First buzz of the round: the steal sound if a non-owner beat the round owner.
  // In the expert round people buzz one at a time, so announce each new buzz.
  const first = s.mode === "hard" ? b.queue[b.queue.length - 1] : b.queue[0];
  const key = first ? b.round + ":" + first.id : null;
  if (key && key !== lastBuzzKey) first.steal ? sounds.steal() : sounds.buzz();
  lastBuzzKey = key;

  // Expert round: whose round it is, shown above everything.
  const ownerLine = s.mode === "hard" && b.owner
    ? `<div class="owner-line"><b>${esc(b.ownerName)}</b>'s round · +${b.ownerPoints} · steal +${b.stealPoints} · wrong −${b.hardPenalty}</div>`
    : "";

  const judged = cur && cur.status === "correct" ? b.round + ":" + cur.id : null;
  if (judged && judged !== lastJudged) sounds.correct();
  lastJudged = judged;

  // Wrong answers (including auto-wrong on time-up). Only sounds on a new
  // wrong in the same round, so joining late or resetting stays silent.
  const wrongs = b.queue.filter((q) => q.status === "wrong").length;
  if (lastWrong && lastWrong.round === b.round && wrongs > lastWrong.n) sounds.wrong();
  lastWrong = { round: b.round, n: wrongs };

  const others = b.queue
    .filter((q) => q.id !== b.current)
    .map((q) => `<span class="${q.status || ""}">${esc(q.name)}</span>`)
    .join("");

  if (cur) {
    const correct = b.currentStatus === "correct";
    const who = s.players.find((p) => p.id === cur.id);
    const sub = correct
      ? cur.steal ? `Stolen! +${cur.points}` : `Correct! +${cur.points}`
      : cur.steal ? "STEAL!" : b.queue[0].id === cur.id ? "Buzzed in first" : "Now answering";
    setStage(
      `b:${b.round}:${cur.id}:${b.currentStatus}:${others}:${ownerLine}:${JSON.stringify(who && who.avatar)}`,
      `${ownerLine}<div class="sub ${cur.steal ? "steal" : ""}">${sub}</div>
       <div class="winner-av pop">${avatarSVG(who && who.avatar, 200)}</div>
       <div class="winner pop ${correct ? "correct" : ""} ${cur.steal && !correct ? "steal" : ""}">${esc(cur.name)}</div>
       ${correct ? "" : timerHTML()}
       ${others ? `<div class="dqueue">${others}</div>` : ""}`
    );
  } else if (s.mode === "hard" && !b.owner) {
    setStage(`b:${b.round}:noowner`, `<div class="hint">Waiting for a round owner…</div>`);
  } else if (b.open) {
    setStage(`b:${b.round}:open:${others}:${ownerLine}`,
      `${ownerLine}<div class="hint live pop">Buzzers are open</div>${others ? `<div class="dqueue">${others}</div>` : ""}`);
  } else {
    setStage(`b:${b.round}:locked:${others}:${ownerLine}`, `${ownerLine}<div class="hint">Get ready…</div>`);
  }
}

function renderMC(s) {
  const m = s.mc;
  if (!m.started) {
    setStage("mc:none", `<div class="hint">Multiple choice — get ready…</div>`);
    return;
  }
  const reveal = m.correct ? m.round + m.correct : null; // the host can reveal another letter after a slip
  if (reveal && reveal !== lastReveal) sounds.reveal();
  lastReveal = reveal || lastReveal;

  const choices = m.choices.map((c) => `
    <div class="dchoice ${m.correct === c ? "is-correct" : ""}" style="background:${choiceColor(c)}">
      <span class="L">${c}</span>
      ${m.counts ? `<span class="cnt">${m.counts[c]}</span>` : ""}
    </div>`).join("");
  const status = m.correct
    ? `Answer: <b style="color:var(--text)">${m.correct}</b>`
    : m.open ? `${m.answered} / ${m.total} answered` : `Answers locked · ${m.answered} / ${m.total} answered`;
  const html = `<div class="dchoices ${m.correct ? "revealed" : ""}">${choices}</div>
    ${m.open ? timerHTML() : ""}
    <div class="count">${status}</div>`;
  setStage("mc:" + html, html, ["mc", m.choices.length, m.open, m.correct].join());
}

// Lock in: the countdown, big, and everyone's name ticked off as they finish.
let lastLockInDone = null;
function renderLockIn(s) {
  const li = s.lockin;
  const key = li.ended === "all" ? li.round : 0;
  if (lastLockInDone !== null && key && key !== lastLockInDone) sounds.reveal();
  lastLockInDone = key;
  if (!li.started) {
    setStage("li:none", `<div class="hint">Get ready…</div>`);
    return;
  }
  const done = new Set(li.done);
  const headline = li.open ? `<div class="sub">Tap <b>I'm done</b> on your phone when you've got it</div>`
    : li.ended === "all" ? `<div class="hint live pop">Everyone's locked in!</div>`
    : li.ended === "time" ? `<div class="hint pop">Time's up!</div>`
    : `<div class="hint">Pens down</div>`;
  const html = `${headline}
    ${li.open ? timerHTML() : ""}
    <div class="count">${li.lockedIn} / ${li.total} locked in</div>
    <ul class="lobby-names li-names">${s.players.map((p) => `
      <li class="${done.has(p.id) ? "done" : ""}">${avatarSVG(p.avatar, 56)}${esc(p.name)}${done.has(p.id) ? '<span class="li-check">✓</span>' : ""}</li>`).join("")}</ul>`;
  setStage("li:" + html, html, ["li", headline, ...s.players.map((p) => p.name)].join());
}

function renderBoard(s) {
  $(".board > h2").textContent = s.hideScores ? "Players" : "Scoreboard";
  $("#noPlayers").hidden = s.players.length > 0;
  const html = boardRows(s);
  if (html === lastBoard) return;
  lastBoard = html;
  $("#board").innerHTML = html;
}

function boardRows(s) {
  // Hidden scores: just the players, in join order, with no ranks or scores.
  if (s.hideScores) {
    return s.players.map((p) => {
      const buzzing = isBuzzMode(s.mode) && s.buzzer.current === p.id;
      const owns = s.mode === "hard" && s.buzzer.owner === p.id;
      return `<li class="${buzzing ? "buzzing" : ""}">
        ${avatarSVG(p.avatar, 34)}<span class="nm">${esc(p.name)}</span>${owns ? '<span class="tag owner">OWNER</span>' : ""}</li>`;
    }).join("");
  }
  const sorted = [...s.players].sort((a, b) => b.score - a.score);
  const max = Math.max(1, ...sorted.map((p) => p.score));
  let rank = 0, prevScore = null;
  return sorted
    .map((p, i) => {
      if (p.score !== prevScore) rank = i + 1;
      prevScore = p.score;
      const buzzing = isBuzzMode(s.mode) && s.buzzer.current === p.id;
      const owns = s.mode === "hard" && s.buzzer.owner === p.id;
      return `<li class="${rank === 1 && p.score > 0 ? "first" : ""} ${buzzing ? "buzzing" : ""}">
        <span class="bg" style="width:${Math.max(0, p.score / max) * 100}%"></span>
        <span class="rank">${rank}</span>
        ${avatarSVG(p.avatar, 34)}<span class="nm">${esc(p.name)}</span>${owns ? '<span class="tag owner">OWNER</span>' : ""}
        <span class="sc">${p.score}</span></li>`;
    })
    .join("");
}

// Lobby: who has joined so far, while the room fills up.
function renderLobby(s) {
  const n = s.players.length;
  const html = `<div class="break-title">${s.locked ? "Waiting room" : "Join the game"}</div>
    <div class="count">${n} ${n === 1 ? "player" : "players"} in the waiting room</div>
    <ul class="lobby-names">${s.players.map((p) => `<li>${avatarSVG(p.avatar, 64)}${esc(p.name)}</li>`).join("")}</ul>`;
  setStage("lobby:" + html, html);
}

// Break: the whole stage is a big ranked scoreboard (or just the names, if scores are hidden).
function renderBreak(s) {
  if (s.hideScores) {
    const html = `<div class="break-title">Break time</div>
      <div class="count">Scores are secret until the final results</div>
      <ul class="lobby-names">${s.players.map((p) => `<li>${avatarSVG(p.avatar, 64)}${esc(p.name)}</li>`).join("")}</ul>`;
    setStage("break:" + html, html);
    return;
  }
  const rows = standings(s.players);
  const max = Math.max(1, ...rows.map((p) => p.score));
  const html = `<div class="break-title">Break time</div>
    ${rows.length ? "" : `<div class="hint">No players yet</div>`}
    <ol class="break-board">${rows.map((p) => `
      <li class="${p.rank === 1 && p.score > 0 ? "first" : ""}">
        <span class="bg" style="width:${Math.max(0, p.score / max) * 100}%"></span>
        <span class="rank">${p.rank}</span>
        ${avatarSVG(p.avatar, 56)}<span class="nm">${esc(p.name)}</span>
        <span class="sc">${p.score}</span>
      </li>`).join("")}</ol>`;
  setStage("break:" + html, html);
}

// Final results: a podium (2nd, 1st, 3rd), announced one place at a time by the
// host; everyone else is listed below it once the winner is out. The server
// sends only announced places, so every unannounced podium spot is a single "?"
// (a tie only shows when it's revealed).
function renderFinal(s) {
  const f = s.final;
  const n = Math.min(3, s.players.length);
  const winners = f.places.filter((p) => p.rank === 1);
  const rest = f.places.filter((p) => p.rank > 3);

  // A fanfare for each announcement, a bigger one for the winner.
  const key = f.places.length;
  if (lastFinal !== null && key > lastFinal) winners.length ? (sounds.reveal(), setTimeout(sounds.correct, 450)) : sounds.reveal();
  lastFinal = key;

  const col = (rk) => {
    const g = f.places.filter((p) => p.rank === rk);
    const people = g.length
      ? g.map((p) => `<div class="pod-person pop">${avatarSVG(p.avatar, 120)}<div class="pod-name">${esc(p.name)}</div><div class="pod-score">${p.score} pts</div></div>`).join("")
      : `<div class="pod-person secret"><div class="pod-q">?</div></div>`;
    return `<div class="pod-col r${rk}">${people}<div class="pod-block"><span>${ordinal(rk)}</span></div></div>`;
  };
  // Once everything is out, drop podium places nobody holds (e.g. no 2nd after a tie for 1st).
  const cols = [2, 1, 3].filter((rk) => rk <= n && (!f.done || f.places.some((p) => p.rank === rk)));
  const headline = winners.length
    ? `<div class="final-winner pop">🏆 ${winners.map((p) => esc(p.name)).join(" &amp; ")} ${winners.length > 1 ? "win" : "wins"}!</div>`
    : f.winnerNext ? `<div class="sub">And the winner is…</div>` : "";
  const html = `<div class="break-title">Final results</div>${headline}
    ${n ? `<div class="podium">${cols.map(col).join("")}</div>` : `<div class="hint">No players</div>`}
    ${rest.length ? `<ol class="final-rest">${rest.map((p) => `
      <li><span class="rank">${ordinal(p.rank)}</span>${avatarSVG(p.avatar, 36)}<span class="nm">${esc(p.name)}</span><span class="sc">${p.score}</span></li>`).join("")}</ol>` : ""}`;
  setStage("final:" + html, html);
}

// Scoreboard rooms: the current round's name over the standings, a
// round-by-round table, or nothing while the host keeps the scores secret.
function renderScoreboard(s) {
  document.title = "Scoreboard · Presenter";
  $("#soundBtn").hidden = true; // nothing plays in a scoreboard room
  const title = s.round == null ? "Scoreboard" : s.rounds[s.round];
  const rows = standings(s.players);
  let body;
  if (!rows.length) {
    body = `<div class="hint">Teams coming up…</div>`;
  } else if (s.screen === "hidden") {
    body = `<div class="hint">Scores coming up…</div>`;
  } else if (s.screen === "rounds") {
    const other = rows.some((p) => p.other);
    body = `<div class="sb-table-wrap big"><table class="sb-grid big">
      <thead><tr><th></th><th class="tn">Team</th>
        ${s.rounds.map((r, i) => `<th class="${i === s.round ? "cur" : ""}">${esc(r)}</th>`).join("")}
        ${other ? "<th>Other</th>" : ""}<th>Total</th></tr></thead>
      <tbody>${rows.map((p) => `<tr class="${p.rank === 1 && p.score > 0 ? "first" : ""}">
        <td class="rk">${p.rank}</td><td class="tn">${esc(p.name)}</td>
        ${p.rounds.map((n, i) => `<td class="${i === s.round ? "cur" : ""}">${n}</td>`).join("")}
        ${other ? `<td>${p.other}</td>` : ""}<td class="tot">${p.score}</td></tr>`).join("")}</tbody>
    </table></div>`;
  } else {
    const max = Math.max(1, ...rows.map((p) => p.score));
    body = `<ol class="break-board">${rows.map((p) => `
      <li class="${p.rank === 1 && p.score > 0 ? "first" : ""}">
        <span class="bg" style="width:${Math.max(0, p.score / max) * 100}%"></span>
        <span class="rank">${p.rank}</span><span class="nm">${esc(p.name)}</span>
        <span class="sc">${p.score}</span>
      </li>`).join("")}</ol>`;
  }
  const html = `<div class="break-title">${esc(title)}</div>${body}`;
  setStage("sb:" + html, html);
}
