// Host page for a scoreboard room: teams, rounds and points typed in by the host.
const code = (qs("code") || "").toUpperCase();
const token = code && store.get("gs_host_" + code);
let state = null;

const act = (action, extra = {}) =>
  api("/api/host", { code, token, action, ...extra }).catch((e) => { toast(e.message); throw e; });
const quiet = (p) => p.catch(() => {}); // the error was already shown

if (!code || !token) {
  $("#notHost").hidden = false;
} else {
  start();
}

function start() {
  $("#app").hidden = false;
  $("#code").textContent = code;
  document.title = `Scoreboard ${code} · Game Night Room`;
  $("#displayLink").href = "/display?code=" + code;
  store.set("gs_last_host", code);

  connect({ code, role: "host", token }, onState, (ok) => {
    $("#conn").innerHTML = ok ? '<span class="dot on"></span> Live' : '<span class="dot"></span> Reconnecting…';
  });

  // rounds
  $("#roundForm").onsubmit = (e) => {
    e.preventDefault();
    quiet(act("addRound", { name: $("#roundName").value }).then(() => ($("#roundName").value = "")));
  };
  $("#roundChips").onclick = (e) => {
    const b = e.target.closest("[data-round]");
    if (b) quiet(act("setRound", { round: +b.dataset.round }));
  };
  $("#renameRound").onclick = () => {
    if (state.round == null) return;
    const v = prompt("Rename round:", state.rounds[state.round]);
    if (v && v.trim()) quiet(act("renameRound", { round: state.round, name: v }));
  };

  // points
  $("#entryForm").onsubmit = (e) => {
    e.preventDefault();
    const points = {};
    $$("#entryList input").forEach((inp) => {
      const v = inp.value.trim();
      if (v !== "" && !isNaN(+v) && +v !== 0) points[inp.dataset.id] = Math.round(+v);
    });
    if (!Object.keys(points).length) return toast("Type some points first");
    quiet(act("awardPoints", { points }).then(() => {
      $$("#entryList input").forEach((inp) => (inp.value = ""));
      $("#entryList input")?.focus();
    }));
  };
  $("#entryList").onclick = (e) => {
    const b = e.target.closest("[data-step]");
    if (b) quiet(act("adjustScore", { playerId: b.closest("li").dataset.id, delta: +b.dataset.step }));
  };

  // teams
  $("#teamForm").onsubmit = (e) => {
    e.preventDefault();
    quiet(act("addTeam", { name: $("#teamNames").value }).then(() => ($("#teamNames").value = "")));
  };
  $("#teamNames").onkeydown = (e) => {
    if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) $("#teamForm").requestSubmit();
  };
  $("#grid").onclick = (e) => {
    const el = e.target.closest("[data-act]");
    if (!el) return;
    const p = state.players.find((x) => x.id === el.closest("tr").dataset.id);
    if (!p) return;
    switch (el.dataset.act) {
      case "rename": {
        const v = prompt("Rename team:", p.name);
        if (v && v.trim() && v.trim() !== p.name) quiet(act("renameTeam", { playerId: p.id, name: v }));
        break;
      }
      case "set": {
        const v = prompt(`Set total for ${p.name}:`, p.score);
        if (v !== null && v.trim() !== "" && !isNaN(+v)) quiet(act("setScore", { playerId: p.id, score: Math.round(+v) }));
        break;
      }
      case "kick":
        if (confirm(`Remove ${p.name} from the scoreboard?`)) quiet(act("kick", { playerId: p.id }));
        break;
    }
  };

  $$("#screenTabs .btn").forEach((b) => (b.onclick = () => quiet(act("setScreen", { screen: b.dataset.screen }))));
  $("#resetScores").onclick = () => {
    if (confirm("Reset every team's score to 0? The round-by-round table is cleared too.")) quiet(act("resetScores"));
  };
  $("#pointLog").onclick = (e) => {
    const btn = e.target.closest("[data-undo]");
    if (!btn) return;
    const entry = state.log.find((x) => x.id === +btn.dataset.undo);
    if (entry && confirm(`Undo ${signed(entry.delta)} for ${entry.name}?\n(${entry.reason})`)) {
      quiet(act("undoPoints", { entryId: entry.id }));
    }
  };
  $("#logCsv").onclick = () => downloadCsv();
  $("#endBtn").onclick = () => {
    if (confirm("End this scoreboard? Scores will be lost.")) quiet(act("endRoom"));
  };
}

function onState(s) {
  if (s.error === "unauthorized" || s.ended) {
    $("#app").hidden = true;
    $("#notHost").hidden = false;
    $("#notHost h1").textContent = s.ended ? "Scoreboard ended" : "Not the host";
    $("#notHostMsg").textContent = s.ended
      ? "This scoreboard has been closed (or the server restarted)."
      : "This browser didn't create this scoreboard, so it can't control it.";
    store.del("gs_host_" + code);
    return;
  }
  if (s.kind !== "scoreboard") { location.replace("/host?code=" + code); return; }
  state = s;
  renderRounds(s);
  renderEntry(s);
  renderGrid(s);
  renderLog(s);
  $$("#screenTabs .btn").forEach((b) => b.classList.toggle("active", b.dataset.screen === s.screen));
}

const roundLabel = (s) => (s.round == null ? "no round" : s.rounds[s.round]);

function renderRounds(s) {
  $("#roundChips").innerHTML = s.rounds.length
    ? s.rounds.map((r, i) => `<button class="btn small ${i === s.round ? "primary" : "ghost"}" data-round="${i}"
        title="${i === s.round ? "Points go to this round" : "Score this round"}">${i + 1}. ${esc(r)}</button>`).join("")
    : `<span class="muted">No rounds yet. Add one to label the points you give out.</span>`;
  $("#entryRound").textContent = roundLabel(s);
  $("#renameRound").hidden = s.round == null;
}

// The entry boxes are only rebuilt when the teams change, so typed numbers survive updates.
function renderEntry(s) {
  $("#noTeams").hidden = s.players.length > 0;
  $("#awardBtn").hidden = s.players.length === 0;
  const key = s.players.map((p) => p.id + ":" + p.name).join("|");
  const list = $("#entryList");
  if (list.dataset.key !== key) {
    const typed = {};
    $$("input", list).forEach((i) => (typed[i.dataset.id] = i.value));
    list.dataset.key = key;
    list.innerHTML = s.players.map((p) => `<li data-id="${p.id}">
        <span class="name">${esc(p.name)}</span>
        <span class="score" title="Total"></span>
        <button type="button" class="btn small bad" data-step="-1" title="Take 1 point away now">−1</button>
        <button type="button" class="btn small good" data-step="1" title="Give 1 point now">+1</button>
        <input class="sb-pts" type="number" inputmode="numeric" step="1" data-id="${p.id}" placeholder="0" aria-label="Points for ${esc(p.name)}" value="${esc(typed[p.id] || "")}">
      </li>`).join("");
  }
  s.players.forEach((p) => {
    const li = $(`li[data-id="${p.id}"] .score`, list);
    if (li) li.textContent = p.score;
  });
}

function renderGrid(s) {
  const rows = standings(s.players);
  const other = rows.some((p) => p.other);
  if (!rows.length) { $("#grid").innerHTML = ""; return; }
  const head = s.rounds.map((r, i) => `<th class="${i === s.round ? "cur" : ""}" title="${esc(r)}">${i + 1}</th>`).join("");
  $("#grid").innerHTML = `<thead><tr><th></th><th class="tn">Team</th>${head}${other ? '<th title="Points not in a round">Other</th>' : ""}<th>Total</th><th></th></tr></thead>
    <tbody>${rows.map((p) => `<tr data-id="${p.id}">
      <td class="rk">${p.rank}</td>
      <td class="tn"><button class="linkish" data-act="rename" title="Rename">${esc(p.name)}</button></td>
      ${p.rounds.map((n, i) => `<td class="${i === s.round ? "cur" : ""}">${n}</td>`).join("")}
      ${other ? `<td>${p.other}</td>` : ""}
      <td class="tot"><button class="linkish" data-act="set" title="Set total">${p.score}</button></td>
      <td><button class="btn small ghost" data-act="kick" title="Remove team">✕</button></td>
    </tr>`).join("")}</tbody>`;
}

const LOG_SHOWN = 200;

function renderLog(s) {
  $("#noLog").hidden = s.log.length > 0;
  $("#pointLog").innerHTML = s.log.slice(0, LOG_SHOWN).map((e) => `
    <li class="${e.undone ? "undone" : ""}">
      <span class="when">${clock(e.at)}</span>
      <span class="name">${esc(e.name)}</span>
      <span class="delta ${e.delta > 0 ? "up" : "down"}">${signed(e.delta)}</span>
      <span class="total" title="Total after this change">→ ${e.total}</span>
      ${e.undone || e.undoOf ? "" : `<button class="btn small ghost" data-undo="${e.id}" title="Undo this change">Undo</button>`}
      <span class="why">${esc(e.reason)}</span>
    </li>`).join("");
}

function downloadCsv() {
  const cell = (v) => `"${String(v).replace(/"/g, '""')}"`;
  // The final table (team per row, round per column), then the full log.
  const rows = [["team", ...state.rounds, "other", "total"]]
    .concat(standings(state.players).map((p) => [p.name, ...p.rounds, p.other, p.score]))
    .concat([[], ["time", "team", "change", "total", "reason", "undone"]])
    .concat([...state.log].reverse().map((e) => [new Date(e.at).toISOString(), e.name, e.delta, e.total, e.reason, e.undone ? "yes" : ""]));
  const blob = new Blob([rows.map((r) => r.map(cell).join(",")).join("\n")], { type: "text/csv" });
  const a = document.createElement("a");
  a.href = URL.createObjectURL(blob);
  a.download = `scoreboard-${code}.csv`;
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 1000);
}
