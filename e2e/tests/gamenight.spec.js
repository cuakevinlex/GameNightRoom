// End-to-end tests: real browsers for the host, each contestant (phone-sized)
// and the presenter screen, all talking to a running server.
const { test, expect } = require("@playwright/test");

// --- helpers -------------------------------------------------------------------

async function startRoom(browser) {
  const ctx = await browser.newContext();
  const host = await ctx.newPage();
  host.on("dialog", (d) => d.accept()); // confirm() prompts (kick, end room)
  await host.goto("/");
  await host.click("#createBtn");
  await host.waitForURL(/\/host\?code=/);
  const code = new URL(host.url()).searchParams.get("code");
  await expect(host.locator("#conn")).toContainText("Live");
  return { host, code };
}

async function joinPlayer(browser, code, name) {
  const ctx = await browser.newContext({ viewport: { width: 400, height: 800 }, hasTouch: true });
  const page = await ctx.newPage();
  await page.goto(`/play?code=${code}`);
  await page.fill("#name", name);
  await page.click("#joinBtn");
  await expect(page.locator("#myName")).toHaveText(name);
  return page;
}

async function openPresenter(browser, code) {
  const page = await (await browser.newContext({ viewport: { width: 1600, height: 900 } })).newPage();
  await page.goto(`/display?code=${code}`);
  await expect(page.locator("#code")).toHaveText(code);
  return page;
}

const hostRow = (host, name) => host.locator("#playerList li", { hasText: name });
const buzzBtn = (page) => page.locator("#buzzBtn");
const status = (page) => page.locator("#stage .status-line");

async function setNumber(page, selector, value) {
  await page.fill(selector, String(value));
  await page.press(selector, "Tab"); // fires the change event that saves it
}

// Leave the waiting room: the mode tabs appear and play begins in Buzzer mode.
async function startGame(host) {
  await host.click("#startGame");
  await expect(host.locator(".tabs")).toBeVisible();
}

async function switchMode(host, mode) {
  await host.click(`.tabs .btn[data-mode="${mode}"]`);
  await expect(host.locator(`.tabs .btn[data-mode="${mode}"]`)).toHaveClass(/active/);
}

// --- tests -----------------------------------------------------------------------

test("landing page creates a room and the host sees joining players", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  await expect(host.locator("#code")).toHaveText(/^[A-Z]{4}$/);
  await expect(host.locator("#noPlayers")).toBeVisible();
  await joinPlayer(browser, code, "Alice");
  await expect(hostRow(host, "Alice")).toBeVisible();
  await expect(hostRow(host, "Alice").locator(".dot")).toHaveClass(/on/); // online
  await expect(host.locator("#pcount")).toHaveText("1");
});

test("waiting room: everyone waits until the host starts the game", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  const tv = await openPresenter(browser, code);
  await expect(host.locator("#lobbyPanel")).toBeVisible();
  await expect(host.locator(".tabs")).toBeHidden();
  await expect(host.locator("#startGame")).toBeDisabled(); // nobody here yet
  await expect(tv.locator("#stage")).toContainText("0 players in the waiting room");

  const alice = await joinPlayer(browser, code, "Alice");
  const bob = await joinPlayer(browser, code, "Bob");
  await expect(alice.locator("#stage")).toContainText("Waiting for the host to start");
  await expect(alice.locator("#stage .lobby-names")).toContainText("Bob");
  await expect(tv.locator("#stage")).toContainText("2 players in the waiting room");
  await expect(tv.locator("#stage .lobby-names")).toContainText("Alice");
  await expect(buzzBtn(alice)).toHaveCount(0);

  // avatars: everyone gets one; contestants edit theirs in the waiting room
  await expect(hostRow(host, "Alice").locator("svg.avatar")).toBeVisible();
  await expect(tv.locator("#stage .lobby-names svg.avatar")).toHaveCount(2);
  const face = alice.locator('#avRows [data-part="face"]');
  await expect(alice.locator("#avatarEditor")).toBeVisible();
  await alice.locator("#avRows [data-part=hair] [data-step='1']").click();
  for (let i = 0; i < 7 && (await face.locator(".av-value").textContent()) !== "Cat"; i++) {
    await face.locator("[data-step='1']").click();
    await alice.waitForTimeout(100);
  }
  await expect(face.locator(".av-value")).toHaveText("Cat");
  await alice.reload(); // saved on the server
  await expect(alice.locator('#avRows [data-part="face"] .av-value')).toHaveText("Cat");
  // no quick tap is lost when updates come in late: Dog, Bear, Frog, Robot, Human
  await alice.evaluate(async () => {
    const draw = drawWhenFree;
    drawWhenFree = (update) => setTimeout(draw, 120, update);
    for (let i = 0; i < 5; i++) {
      $("#avRows [data-part=face] [data-step='1']").click();
      await new Promise((ok) => setTimeout(ok, 50));
    }
  });
  await expect(alice.locator('#avRows [data-part="face"] .av-value')).toHaveText("Human");
  await alice.waitForTimeout(300);
  await expect(alice.locator('#avRows [data-part="face"] .av-value')).toHaveText("Human");

  await startGame(host);
  await expect(alice.locator("#avatarEditor")).toBeHidden(); // locked once the game starts
  await expect(host.locator("#lobbyPanel")).toBeHidden();
  await expect(host.locator('.tabs .btn[data-mode="hard"]')).toHaveText("Expert round");
  await expect(host.locator('.tabs .btn[data-mode="buzzer"]')).toHaveClass(/active/);
  await expect(buzzBtn(bob)).toHaveText("BUZZ!");
  await expect(tv.locator("#stage")).toContainText("Buzzers are open");
});

test("joining with a bad code or a taken name shows an error", async ({ browser }) => {
  const { code } = await startRoom(browser);
  await joinPlayer(browser, code, "Alice");
  const page = await (await browser.newContext()).newPage();
  await page.goto(`/play?code=${code}`);
  await page.fill("#name", "alice");
  await page.click("#joinBtn");
  await expect(page.locator("#joinErr")).toContainText("already taken");
  await page.fill("#code", "ZZZZ");
  await page.fill("#name", "Zed");
  await page.click("#joinBtn");
  await expect(page.locator("#joinErr")).toContainText("Room not found");
});

test("buzzer round: queue, wrong, correct, scores everywhere", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  const alice = await joinPlayer(browser, code, "Alice");
  const bob = await joinPlayer(browser, code, "Bob");
  const tv = await openPresenter(browser, code);
  await startGame(host);
  await setNumber(host, "#penalty", 3);

  await buzzBtn(bob).click();
  await expect(buzzBtn(bob)).toHaveText("FIRST!");
  await expect(host.locator("#buzzCurrent .who")).toHaveText("Bob");
  await expect(tv.locator("#stage .winner")).toHaveText("Bob");
  await expect(status(alice)).toContainText("Bob is answering");

  await buzzBtn(alice).click();
  await expect(host.locator("#buzzQueue li")).toHaveCount(2);
  await expect(buzzBtn(alice)).toHaveText("#2");

  await host.click("#buzzWrong");
  await expect(bob.locator("#myScore")).toHaveText("-3");
  await expect(host.locator("#buzzCurrent .who")).toHaveText("Alice");
  await expect(buzzBtn(alice)).toHaveText("YOU'RE UP!");

  await host.click("#buzzCorrect");
  await expect(alice.locator("#myScore")).toHaveText("10");
  await expect(tv.locator("#board li", { hasText: "Alice" }).locator(".sc")).toHaveText("10");
  await expect(buzzBtn(bob)).toHaveClass(/wrong/);

  // reset opens a fresh round for everyone
  await host.click("#buzzReset");
  await expect(buzzBtn(bob)).toHaveText("BUZZ!");
  await expect(host.locator("#buzzQueue li")).toHaveCount(0);
});

test("host can lock buzzers and adjust scores by hand", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  const alice = await joinPlayer(browser, code, "Alice");
  await startGame(host);
  await host.click("#buzzToggle"); // lock
  await expect(buzzBtn(alice)).toHaveText("LOCKED");
  await host.click("#buzzToggle"); // open
  await expect(buzzBtn(alice)).toHaveText("BUZZ!");

  await hostRow(host, "Alice").locator('[data-act="plus"]').click();
  await hostRow(host, "Alice").locator('[data-act="plus"]').click();
  await hostRow(host, "Alice").locator('[data-act="minus"]').click();
  await expect(alice.locator("#myScore")).toHaveText("5"); // the −/+ buttons step by 5

  // quick +1 to +4 buttons, with no minus counterparts
  const row = hostRow(host, "Alice");
  await expect(row.locator('[data-act="add"]')).toHaveText(["+1", "+2", "+3", "+4"]);
  await expect(row.locator('[data-act="minus"]')).toHaveCount(1);
  await row.locator('[data-n="1"]').click();
  await expect(alice.locator("#myScore")).toHaveText("6");
  await row.locator('[data-n="4"]').click();
  await expect(alice.locator("#myScore")).toHaveText("10");
});

test("expert round: owner +5, steal +10 with one buzzer and lockout, wrong -5", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  const alice = await joinPlayer(browser, code, "Alice");
  const bob = await joinPlayer(browser, code, "Bob");
  const cara = await joinPlayer(browser, code, "Cara");
  const tv = await openPresenter(browser, code);
  await startGame(host);

  await switchMode(host, "hard");
  await expect(host.locator("#hardBox")).toBeVisible();

  // no owner yet: nobody can buzz
  await expect(buzzBtn(bob)).toHaveText("LOCKED");
  await expect(status(bob)).toContainText("pick the round owner");
  await expect(host.locator("#buzzCurrent")).toContainText("Pick an owner");
  await expect(tv.locator("#stage")).toContainText("Waiting for a round owner");

  await host.selectOption("#ownerSelect", { label: "Alice" });
  await expect(buzzBtn(bob)).toHaveText("BUZZ!");
  await expect(hostRow(host, "Alice").locator(".tag.owner")).toBeVisible();
  await expect(alice.locator(".owner-line")).toContainText("Your round");
  await expect(bob.locator(".owner-line")).toContainText("steal +10");
  await expect(tv.locator(".owner-line")).toContainText("Alice");

  // Bob buzzes first: a steal attempt. Nobody else can buzz while he answers.
  await buzzBtn(bob).click();
  await expect(buzzBtn(bob)).toHaveText("STEAL!");
  await expect(tv.locator("#stage .sub")).toContainText("STEAL");
  await expect(buzzBtn(cara)).toHaveClass(/locked/);
  await expect(status(cara)).toContainText("Bob is answering");

  // Wrong: -5 for Bob, he is locked out, Cara can now buzz and steal.
  await host.click("#buzzWrong");
  await expect(bob.locator("#myScore")).toHaveText("-5");
  await expect(buzzBtn(bob)).toHaveClass(/wrong/);
  await expect(buzzBtn(cara)).toHaveText("BUZZ!");
  await buzzBtn(cara).click();
  await expect(host.locator("#buzzCorrect")).toContainText("+10");
  await host.click("#buzzCorrect");
  await expect(cara.locator("#myScore")).toHaveText("10");
  await expect(buzzBtn(cara)).toHaveText("✓");

  // New question: the owner answering correctly gets +5.
  await host.click("#buzzReset");
  await buzzBtn(alice).click();
  await expect(host.locator("#buzzCorrect")).toContainText("+5");
  await host.click("#buzzCorrect");
  await expect(alice.locator("#myScore")).toHaveText("5");
});

test("expert round values are configurable", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  const alice = await joinPlayer(browser, code, "Alice");
  const bob = await joinPlayer(browser, code, "Bob");
  await startGame(host);
  await switchMode(host, "hard");
  await host.selectOption("#ownerSelect", { label: "Alice" });
  await setNumber(host, "#stealPoints", 20);
  await setNumber(host, "#hardPenalty", 2);
  await expect(bob.locator(".owner-line")).toContainText("steal +20");

  await buzzBtn(bob).click();
  await host.click("#buzzWrong");
  await expect(bob.locator("#myScore")).toHaveText("-2");
  await buzzBtn(alice).click();
  await host.click("#buzzCorrect");
  await expect(alice.locator("#myScore")).toHaveText("5");
});

test("multiple choice: slider picks A–F, answers and reveal", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  const alice = await joinPlayer(browser, code, "Alice");
  const bob = await joinPlayer(browser, code, "Bob");
  const tv = await openPresenter(browser, code);
  await startGame(host);

  await switchMode(host, "mc");
  await host.locator("#mcChoices").evaluate((el) => {
    el.value = "6";
    el.dispatchEvent(new Event("input"));
  });
  await expect(host.locator("#mcChoicesLabel")).toHaveText("A – F");
  await expect(host.locator("#mcChoicesPreview .letter")).toHaveCount(6);
  await host.click("#mcStart");

  await expect(alice.locator("[data-choice]")).toHaveCount(6);
  await expect(alice.locator("[data-choice]").last()).toHaveAttribute("data-choice", "F");
  await expect(tv.locator(".dchoice")).toHaveCount(6);
  await expect(host.locator("#revealRow [data-reveal]")).toHaveCount(6);

  await alice.click('[data-choice="B"]');
  await alice.click('[data-choice="F"]'); // change of mind
  await bob.click('[data-choice="A"]');
  await expect(alice.locator('[data-choice="F"]')).toHaveClass(/selected/);
  await expect(host.locator("#mcAnswered")).toHaveText("2 / 2 answered");
  await expect(hostRow(host, "Alice").locator(".tag")).toHaveText("F");

  await host.click('[data-reveal="F"]');
  await expect(alice.locator(".result")).toContainText("Correct! +10");
  await expect(bob.locator(".result")).toContainText("it was F (−5)");
  await expect(alice.locator("#myScore")).toHaveText("10");
  await expect(bob.locator("#myScore")).toHaveText("-5"); // default wrong-answer penalty
  await expect(tv.locator(".dchoice.is-correct")).toContainText("F");

  // oops, it was A: revealing that (and confirming) scores the question again
  await expect(host.locator('[data-reveal="F"]')).toBeDisabled();
  await host.click('[data-reveal="A"]');
  await expect(bob.locator(".result")).toContainText("Correct! +10");
  await expect(alice.locator(".result")).toContainText("it was A (−5)");
  await expect(bob.locator("#myScore")).toHaveText("10");
  await expect(alice.locator("#myScore")).toHaveText("-5");
  await expect(tv.locator(".dchoice.is-correct")).toContainText("A");

  // next question with 2 choices
  await host.locator("#mcChoices").evaluate((el) => {
    el.value = "2";
    el.dispatchEvent(new Event("input"));
  });
  await host.click("#mcStart");
  await expect(bob.locator("[data-choice]")).toHaveCount(2);
});

test("multiple choice: the answer timer locks answers when it runs out", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  const alice = await joinPlayer(browser, code, "Alice");
  const bob = await joinPlayer(browser, code, "Bob");
  const tv = await openPresenter(browser, code);
  await startGame(host);
  await setNumber(host, "#answerSeconds", 2);
  await switchMode(host, "mc");
  await host.click("#mcStart");

  await expect(alice.locator("[data-countdown]")).toBeVisible();
  await expect(tv.locator("[data-countdown]")).toBeVisible();
  await expect(host.locator("#mcPanel [data-countdown]")).toBeVisible();
  await alice.click('[data-choice="C"]');

  // after 2s answers lock by themselves: Bob can no longer pick
  await expect(bob.locator("#stage .status-line")).toContainText("Answers locked", { timeout: 5000 });
  await expect(bob.locator('[data-choice="A"]')).toBeDisabled();
  await expect(host.locator("#mcStatus")).toContainText("locked");
  await expect(host.locator("#mcAnswered")).toHaveText("1 / 2 answered");

  // reopening gives a fresh countdown
  await host.click("#mcToggle");
  await expect(bob.locator('[data-choice="A"]')).toBeEnabled();
  await bob.click('[data-choice="A"]');
  await expect(host.locator("#mcAnswered")).toHaveText("2 / 2 answered");
});

test("lock in: the countdown ends early once everyone is done", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  const alice = await joinPlayer(browser, code, "Alice");
  const bob = await joinPlayer(browser, code, "Bob");
  const tv = await openPresenter(browser, code);
  await startGame(host);
  await switchMode(host, "lockin");

  // 15 s to 10 min: out-of-range values are clamped, presets work
  await setNumber(host, "#liSeconds", 5);
  await expect(host.locator("#liSeconds")).toHaveValue("15");
  await host.click('#liPresets [data-secs="600"]');
  await expect(host.locator("#liSeconds")).toHaveValue("600");
  await setNumber(host, "#liSeconds", 90);
  await expect(host.locator("#liSecondsText")).toHaveText("(1:30)");
  await expect(alice.locator("#liBig")).toHaveText("WAIT");
  await expect(alice.locator("#doneBtn")).toHaveCount(0);

  await host.click("#liStart");
  for (const page of [alice, tv, host]) await expect(page.locator("[data-countdown]:visible")).toContainText(/^1:(2\d|30)$/);
  await expect(host.locator("#liSeconds")).toBeDisabled();

  // phones: the big clock on top, the small "I'm done" button below it
  const clock = await alice.locator(".li-clock").boundingBox();
  const btn = await alice.locator("#doneBtn").boundingBox();
  expect(clock.y + clock.height).toBeLessThan(btn.y);
  expect(clock.height).toBeGreaterThan(btn.height * 2);

  // Alice double-taps "I'm done": the second tap lands on a plain label, not Undo
  const at = { x: btn.x + btn.width / 2, y: btn.y + btn.height / 2 };
  await alice.touchscreen.tap(at.x, at.y);
  await alice.touchscreen.tap(at.x, at.y);
  await expect(alice.locator("#lockedBar")).toBeVisible();
  await expect(alice.locator("#stage .status-line")).toContainText("waiting for 1 more");
  await expect(host.locator("#liCount")).toHaveText("1 / 2 locked in");
  await expect(tv.locator(".li-names li.done")).toHaveText(["Alice✓"]);
  // Undo sits away from the button, above it
  const undo = await alice.locator("#unlockBtn").boundingBox();
  expect(undo.y + undo.height).toBeLessThan(btn.y);
  // ...and a tap on it right after locking in is ignored as a stray tap
  await alice.click("#unlockBtn");
  await alice.waitForTimeout(300);
  await expect(host.locator("#liCount")).toHaveText("1 / 2 locked in");
  // a deliberate Undo a moment later works
  await alice.waitForTimeout(1500);
  await alice.click("#unlockBtn");
  await expect(host.locator("#liCount")).toHaveText("0 / 2 locked in");
  await alice.click("#doneBtn");

  // Bob is the last one: the round ends right away, timer gone
  await bob.click("#doneBtn");
  await expect(host.locator("#liStatus")).toContainText("Everyone's locked in!");
  await expect(tv.locator("#stage")).toContainText("Everyone's locked in!");
  await expect(bob.locator("#liBig")).toHaveText("ALL IN");
  await expect(tv.locator("[data-countdown]")).toHaveCount(0);
  await expect(host.locator("#liSeconds")).toBeEnabled();

  // next question: fresh round, the host can end it early
  await host.click("#liStart");
  await expect(bob.locator("#doneBtn")).toHaveText("I'm done");
  await host.click("#liEnd");
  await expect(bob.locator("#stage .status-line")).toHaveText("The host ended the countdown");
});

test("multiple choice: one answer only locks in the first tap", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  const alice = await joinPlayer(browser, code, "Alice");
  await startGame(host);
  await switchMode(host, "mc");
  await host.check("#mcOneShot");
  await host.click("#mcStart");
  await expect(alice.locator("#stage .status-line")).toContainText("one try only");

  await alice.click('[data-choice="B"]');
  await expect(alice.locator("#stage .status-line")).toContainText("Locked in: B");
  await expect(alice.locator('[data-choice="C"]')).toBeDisabled();
  await expect(hostRow(host, "Alice").locator(".tag")).toHaveText("B");
});

test("answer timer: auto-wrong passes the turn on", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  const alice = await joinPlayer(browser, code, "Alice");
  const bob = await joinPlayer(browser, code, "Bob");
  await startGame(host);
  await setNumber(host, "#penalty", 2);
  await setNumber(host, "#answerSeconds", 2);
  await host.check("#autoWrong");

  await buzzBtn(alice).click();
  await buzzBtn(bob).click();
  await expect(alice.locator("[data-countdown]")).toBeVisible();
  await expect(status(alice)).toContainText("Time's up", { timeout: 5000 });
  await expect(alice.locator("#myScore")).toHaveText("-2");
  await expect(host.locator("#buzzQueue")).toContainText("time's up");
  await expect(buzzBtn(bob)).toHaveText("YOU'RE UP!");
});

test("switching to multiple choice mid-buzz updates every contestant", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  const alice = await joinPlayer(browser, code, "Alice");
  const bob = await joinPlayer(browser, code, "Bob");
  await startGame(host);
  await buzzBtn(bob).click();
  await expect(buzzBtn(alice)).toHaveText("BUZZ!");
  await switchMode(host, "mc"); // without resetting the buzzer
  await host.click("#mcStart");
  await expect(alice.locator("[data-choice]")).toHaveCount(4);
  await expect(bob.locator("[data-choice]")).toHaveCount(4);
});

test("point log: host sees every change, can undo and export; presenter shows it, players don't", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  const alice = await joinPlayer(browser, code, "Alice");
  const bob = await joinPlayer(browser, code, "Bob");
  const tv = await openPresenter(browser, code);
  await startGame(host);
  await expect(host.locator("#noLog")).toBeVisible();
  await expect(tv.locator("#historyBox")).toBeHidden();

  await buzzBtn(alice).click();
  await host.click("#buzzCorrect");
  await hostRow(host, "Bob").locator('[data-act="minus"]').click();

  const entries = host.locator("#pointLog li");
  await expect(entries).toHaveCount(2);
  await expect(entries.first()).toContainText("Bob");
  await expect(entries.first()).toContainText("−5");
  await expect(entries.first()).toContainText("Host adjustment");
  await expect(entries.last()).toContainText("Alice");
  await expect(entries.last()).toContainText("+10");
  await expect(entries.last()).toContainText("Buzzer: correct");

  // the presenter's history starts collapsed; contestants get no history
  await expect(tv.locator("#historyBox")).toBeVisible();
  await expect(tv.locator("#history")).toBeHidden();
  await expect(alice.locator("#historyBox")).toHaveCount(0);

  // opening it (click) shows every change, and the choice sticks after a reload
  await tv.click("#historyBox summary");
  await expect(tv.locator("#history li")).toHaveCount(2);
  await expect(tv.locator("#history li").first()).toContainText("Bob");
  await expect(tv.locator("#history li").last()).toContainText("Buzzer: correct");
  await tv.reload();
  await expect(tv.locator("#history li")).toHaveCount(2);
  await tv.keyboard.press("h"); // H hides it again
  await expect(tv.locator("#history")).toBeHidden();

  // undo Bob's −5
  await entries.first().locator("[data-undo]").click(); // confirm() is auto-accepted
  await expect(bob.locator("#myScore")).toHaveText("0");
  await expect(entries).toHaveCount(3);
  await expect(entries.first()).toContainText("Undo: Host adjustment");
  await expect(entries.nth(1)).toHaveClass(/undone/);
  await expect(entries.first().locator("[data-undo]")).toHaveCount(0); // an undo can't be undone

  // CSV export, oldest first
  const [download] = await Promise.all([host.waitForEvent("download"), host.click("#logCsv")]);
  expect(download.suggestedFilename()).toBe(`points-${code}.csv`);
  const csv = await require("fs").promises.readFile(await download.path(), "utf8");
  const lines = csv.trim().split("\n");
  expect(lines[0]).toBe('"time","player","change","total","reason","undone"');
  expect(lines).toHaveLength(4);
  expect(lines[1]).toContain('"Alice","10","10","Buzzer: correct"');
  expect(lines[2]).toContain('"Bob","-5","-5","Host adjustment","yes"');
});

test("break mode shows the standings everywhere and pauses play", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  const alice = await joinPlayer(browser, code, "Alice");
  const bob = await joinPlayer(browser, code, "Bob");
  const cara = await joinPlayer(browser, code, "Cara");
  const tv = await openPresenter(browser, code);
  await startGame(host);
  await hostRow(host, "Bob").locator('[data-act="plus"]').click();
  await hostRow(host, "Bob").locator('[data-act="plus"]').click();
  await hostRow(host, "Cara").locator('[data-act="plus"]').click();

  await switchMode(host, "break");
  await expect(alice.locator("#avatarEditor")).toBeVisible(); // looks can change during a break
  await expect(host.locator("#breakPanel")).toBeVisible();
  await expect(host.locator("#buzzerPanel")).toBeHidden();

  // presenter: full-width ranked board, Bob first
  await expect(tv.locator(".break-title")).toContainText("Break time");
  await expect(tv.locator(".break-board li")).toHaveCount(3);
  await expect(tv.locator(".break-board li").first()).toContainText("Bob");
  await expect(tv.locator(".break-board li").first()).toContainText("10");
  await expect(tv.locator("aside.board")).toBeHidden();

  // phones: own rank plus everyone's scores, no buzzer
  await expect(alice.locator("#stage .status-line")).toContainText("#3 of 3");
  await expect(bob.locator("#stage .status-line")).toContainText("#1 of 3");
  await expect(cara.locator(".break-board li.me")).toContainText("Cara");
  await expect(alice.locator("#buzzBtn")).toHaveCount(0);

  // scores still update live during the break
  await hostRow(host, "Alice").locator('[data-act="plus"]').click();
  await hostRow(host, "Alice").locator('[data-act="plus"]').click();
  await hostRow(host, "Alice").locator('[data-act="plus"]').click();
  await expect(tv.locator(".break-board li").first()).toContainText("Alice");
  await expect(alice.locator("#stage .status-line")).toContainText("#1 of 3");

  // back to the game
  await switchMode(host, "buzzer");
  await expect(buzzBtn(alice)).toHaveText("BUZZ!");
  await expect(tv.locator("aside.board")).toBeVisible();
});

test("contestant survives a reload; kicked contestant is told", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  const alice = await joinPlayer(browser, code, "Alice");
  await startGame(host);
  await hostRow(host, "Alice").locator('[data-act="plus"]').click();
  await alice.reload();
  await expect(alice.locator("#myName")).toHaveText("Alice");
  await expect(alice.locator("#myScore")).toHaveText("5");

  await hostRow(host, "Alice").locator('[data-act="kick"]').click();
  await expect(alice.locator("#endedTitle")).toHaveText("You were removed");
  await expect(host.locator("#playerList li")).toHaveCount(0);

  // They can't come back: not from the same phone under a new name...
  await alice.goto(`/play?code=${code}`);
  await alice.fill("#name", "Not Alice");
  await alice.click("#joinBtn");
  await expect(alice.locator("#joinErr")).toContainText("removed you");
  // ...nor under the same name from another phone.
  const other = await (await browser.newContext({ viewport: { width: 400, height: 800 } })).newPage();
  await other.goto(`/play?code=${code}`);
  await other.fill("#name", "alice");
  await other.click("#joinBtn");
  await expect(other.locator("#joinErr")).toContainText("removed you");

  // Until the host lets them back in.
  await expect(host.locator("#bannedList li")).toContainText("Alice");
  await host.click("#bannedList [data-unban]");
  await expect(host.locator("#bannedBox")).toBeHidden();
  await alice.click("#joinBtn");
  await expect(alice.locator("#myName")).toHaveText("Not Alice");
});

test("ending the room tells everyone", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  const alice = await joinPlayer(browser, code, "Alice");
  const tv = await openPresenter(browser, code);
  await startGame(host);
  await host.click("#endBtn");
  await expect(alice.locator("#endedTitle")).toHaveText("Thanks for playing!");
  await expect(tv.locator("#pickErr")).toContainText("ended");
  await expect(host.locator("#notHost h1")).toHaveText("Room ended");
});

test("a second browser can't control someone else's room", async ({ browser }) => {
  const { code } = await startRoom(browser);
  const other = await (await browser.newContext()).newPage();
  await other.goto(`/host?code=${code}`);
  await expect(other.locator("#notHost")).toBeVisible();
});

test("scoreboard room: teams and round points typed in by the host, shown on the presenter", async ({ browser }) => {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 1000 } });
  const host = await ctx.newPage();
  host.on("dialog", (d) => d.accept());
  await host.goto("/");
  await host.click("#createSbBtn");
  await host.waitForURL(/\/scoreboard\?code=/);
  const code = new URL(host.url()).searchParams.get("code");
  await expect(host.locator("#conn")).toContainText("Live");

  // Nobody can join it on a phone.
  const phone = await (await browser.newContext()).newPage();
  await phone.goto(`/play?code=${code}`);
  await phone.fill("#name", "Sneaky");
  await phone.click("#joinBtn");
  await expect(phone.locator("body")).toContainText("scoreboard");

  await host.fill("#teamNames", "Quizzly Bears\nLes Quizerables\nTrivia Newton John");
  await host.click("#teamForm button");
  await expect(host.locator("#entryList li")).toHaveCount(3);

  const display = await openPresenter(browser, code);
  await expect(display.locator(".joinbox")).toBeHidden();
  await expect(display.locator(".break-board li")).toHaveCount(3);

  const pts = (name) => host.locator("#entryList li", { hasText: name }).locator("input");
  await host.fill("#roundName", "General knowledge");
  await host.click("#roundForm button");
  await expect(host.locator("#entryRound")).toHaveText("General knowledge");
  await pts("Quizzly Bears").fill("8");
  await pts("Les Quizerables").fill("6");
  await pts("Les Quizerables").press("Enter");
  await expect(pts("Quizzly Bears")).toHaveValue("");
  await expect(display.locator(".break-title")).toHaveText("General knowledge");
  await expect(display.locator(".break-board li").first()).toContainText("Quizzly Bears");
  await expect(display.locator(".break-board li").first()).toContainText("8");

  await host.click("#roundForm button"); // unnamed: "Round 2"
  await expect(host.locator("#entryRound")).toHaveText("Round 2");
  await pts("Les Quizerables").fill("10");
  await pts("Trivia Newton John").fill("4");
  await host.click("#awardBtn");
  await host.locator("#entryList li", { hasText: "Trivia Newton John" }).locator("[data-step='1']").click();

  const row = (name) => host.locator("#grid tbody tr", { hasText: name });
  await expect(row("Les Quizerables")).toContainText("16");
  await expect(row("Trivia Newton John").locator(".tot")).toHaveText("5");
  await expect(host.locator("#pointLog li").first()).toContainText("Round 2");

  await host.click('#screenTabs [data-screen="rounds"]');
  await expect(display.locator(".sb-grid thead")).toContainText("General knowledge");
  await expect(display.locator(".sb-grid tbody tr").first()).toContainText("Les Quizerables");
  await display.screenshot({ path: "test-results/scoreboard-presenter.png" });
  await host.screenshot({ path: "test-results/scoreboard-host.png", fullPage: true });

  await host.click('#screenTabs [data-screen="hidden"]');
  await expect(display.locator("#stage")).toContainText("Scores coming up");

  // Opening /host for a scoreboard room lands on the scoreboard page.
  await host.goto(`/host?code=${code}`);
  await host.waitForURL(/\/scoreboard\?code=/);
});

// --- scoreboard rooms ---------------------------------------------------------------

async function startScoreboard(browser, teams = []) {
  const ctx = await browser.newContext({ viewport: { width: 1400, height: 1000 }, acceptDownloads: true });
  const host = await ctx.newPage();
  const prompts = []; // answers for upcoming prompt() dialogs, in order
  host.on("dialog", (d) => (d.type() === "prompt" ? d.accept(prompts.shift() ?? "") : d.accept()));
  await host.goto("/");
  await host.click("#createSbBtn");
  await host.waitForURL(/\/scoreboard\?code=/);
  const code = new URL(host.url()).searchParams.get("code");
  await expect(host.locator("#conn")).toContainText("Live");
  if (teams.length) {
    await host.fill("#teamNames", teams.join("\n"));
    await host.click("#teamForm button");
    await expect(host.locator("#entryList li")).toHaveCount(teams.length);
  }
  return { host, code, prompts };
}

const sbPts = (host, name) => host.locator("#entryList li", { hasText: name }).locator("input");
const sbRow = (host, name) => host.locator("#grid tbody tr", { hasText: name });

async function addRound(host, name = "") {
  const before = await host.locator("#roundChips [data-round]").count();
  await host.fill("#roundName", name);
  await host.click("#roundForm button");
  await expect(host.locator("#roundChips [data-round]")).toHaveCount(before + 1);
}

test("scoreboard: empty states before any teams or rounds", async ({ browser }) => {
  const { host, code } = await startScoreboard(browser);
  await expect(host.locator("#noTeams")).toBeVisible();
  await expect(host.locator("#awardBtn")).toBeHidden();
  await expect(host.locator("#roundChips")).toContainText("No rounds yet");
  await expect(host.locator("#entryRound")).toHaveText("no round");
  await expect(host.locator("#renameRound")).toBeHidden();
  await expect(host.locator("#noLog")).toBeVisible();
  await expect(host.locator('#screenTabs [data-screen="standings"]')).toHaveClass(/active/);

  const display = await openPresenter(browser, code);
  await expect(display.locator(".break-title")).toHaveText("Scoreboard");
  await expect(display.locator("#stage")).toContainText("Teams coming up");
  await expect(display.locator("#soundBtn")).toBeHidden();
  await expect(display.locator(".joinbox")).toBeHidden();
  await expect(display.locator(".board")).toBeHidden(); // no side scoreboard

  // Adding with nothing typed shows the server's message.
  await host.click("#teamForm button");
  await expect(host.locator("#toast")).toContainText("team name");
});

test("scoreboard: teams added by Ctrl+Enter, duplicates refused, rename and remove", async ({ browser }) => {
  const { host, code, prompts } = await startScoreboard(browser, ["Owls"]);
  await host.fill("#teamNames", "Foxes\nBadgers");
  await host.press("#teamNames", "Control+Enter");
  await expect(host.locator("#entryList li")).toHaveCount(3);
  await expect(host.locator("#teamNames")).toHaveValue("");

  await host.fill("#teamNames", "Hares\nowls");
  await host.click("#teamForm button");
  await expect(host.locator("#toast")).toContainText("owls is already on the scoreboard");
  await expect(host.locator("#entryList li")).toHaveCount(3);
  await expect(host.locator("#teamNames")).toHaveValue("Hares\nowls"); // kept so it can be fixed

  const display = await openPresenter(browser, code);
  prompts.push("Night Owls");
  await sbRow(host, "Owls").locator('[data-act="rename"]').click();
  await expect(sbRow(host, "Night Owls")).toBeVisible();
  await expect(host.locator("#entryList")).toContainText("Night Owls");
  await expect(display.locator(".break-board")).toContainText("Night Owls");

  await sbRow(host, "Badgers").locator('[data-act="kick"]').click();
  await expect(host.locator("#grid tbody tr")).toHaveCount(2);
  await expect(host.locator("#entryList li")).toHaveCount(2);
  await expect(display.locator(".break-board li")).toHaveCount(2);
});

test("scoreboard: typed points survive updates; empty and zero boxes are skipped", async ({ browser }) => {
  const { host, code } = await startScoreboard(browser, ["Owls", "Foxes"]);
  await addRound(host, "Pictures");
  await sbPts(host, "Owls").fill("5");
  // Another change arrives while a number is typed in: it stays.
  await host.fill("#teamNames", "Hares");
  await host.click("#teamForm button");
  await expect(host.locator("#entryList li")).toHaveCount(3);
  await expect(sbPts(host, "Owls")).toHaveValue("5");

  await host.click("#awardBtn");
  await expect(sbRow(host, "Owls").locator(".tot")).toHaveText("5");
  await expect(host.locator("#pointLog li")).toHaveCount(1);

  // Nothing typed (or only zeros): nothing is sent.
  await sbPts(host, "Foxes").fill("0");
  await host.click("#awardBtn");
  await expect(host.locator("#toast")).toContainText("Type some points first");
  await expect(host.locator("#pointLog li")).toHaveCount(1);

  // Negative points take some away; the focus goes back to the first box.
  await sbPts(host, "Owls").fill("-2");
  await sbPts(host, "Owls").press("Enter");
  await expect(sbRow(host, "Owls").locator(".tot")).toHaveText("3");
  await expect(sbPts(host, "Owls")).toBeFocused();
  await expect(host.locator("#entryList li", { hasText: "Owls" }).locator(".score")).toHaveText("3");
});

test("scoreboard: rounds can be renamed and revisited; the table follows", async ({ browser }) => {
  const { host, code, prompts } = await startScoreboard(browser, ["Owls", "Foxes"]);
  const display = await openPresenter(browser, code);
  await addRound(host, "Draft name");
  await sbPts(host, "Owls").fill("4");
  await host.click("#awardBtn");
  await addRound(host); // "Round 2"
  await expect(host.locator("#roundChips")).toContainText("2. Round 2");
  await sbPts(host, "Foxes").fill("6");
  await host.click("#awardBtn");
  await expect(host.locator("#roundChips [data-round='1']")).toHaveClass(/primary/);

  // Back to round 1 to fix a mistake.
  await host.click("#roundChips [data-round='0']");
  await expect(host.locator("#entryRound")).toHaveText("Draft name");
  await expect(display.locator(".break-title")).toHaveText("Draft name");
  await host.locator("#entryList li", { hasText: "Foxes" }).locator("[data-step='1']").click();
  await expect(sbRow(host, "Foxes")).toContainText("1");

  prompts.push("Science");
  await host.click("#renameRound");
  await expect(host.locator("#entryRound")).toHaveText("Science");
  await expect(host.locator("#roundChips")).toContainText("1. Science");

  await host.click('#screenTabs [data-screen="rounds"]');
  const head = display.locator(".sb-grid thead");
  await expect(head).toContainText("Science");
  await expect(head).toContainText("Round 2");
  await expect(display.locator(".sb-grid thead th.cur")).toHaveText("Science");
  // Foxes: 1 + 6 = 7 lead; Owls 4.
  const first = display.locator(".sb-grid tbody tr").first();
  await expect(first).toContainText("Foxes");
  await expect(first.locator(".tot")).toHaveText("7");
  await expect(first).toHaveClass(/first/);
  await expect(host.locator("#pointLog li").first()).toContainText("Draft name"); // logged under its name at the time
});

test("scoreboard: points outside a round show in an Other column", async ({ browser }) => {
  const { host, code } = await startScoreboard(browser, ["Owls"]);
  await sbPts(host, "Owls").fill("2");
  await host.click("#awardBtn");
  await expect(host.locator("#grid thead")).toContainText("Other");
  await expect(host.locator("#pointLog li").first()).toContainText("No round");
  await addRound(host, "R1");
  const display = await openPresenter(browser, code);
  await host.click('#screenTabs [data-screen="rounds"]');
  await expect(display.locator(".sb-grid thead")).toContainText("Other");
});

test("scoreboard: set an exact total, undo, and reset", async ({ browser }) => {
  const { host, code, prompts } = await startScoreboard(browser, ["Owls", "Foxes"]);
  const display = await openPresenter(browser, code);
  await addRound(host, "R1");
  await sbPts(host, "Owls").fill("3");
  await sbPts(host, "Foxes").fill("8");
  await host.click("#awardBtn");
  await expect(display.locator(".break-board li").first()).toContainText("Foxes");

  prompts.push("12");
  await sbRow(host, "Owls").locator('[data-act="set"]').click();
  await expect(sbRow(host, "Owls").locator(".tot")).toHaveText("12");
  await expect(host.locator("#pointLog li").first()).toContainText("R1: set total to 12");
  await expect(display.locator(".break-board li").first()).toContainText("Owls");

  // A prompt answer that isn't a number does nothing.
  prompts.push("lots");
  await sbRow(host, "Owls").locator('[data-act="set"]').click();
  await expect(host.locator("#pointLog li")).toHaveCount(3);

  await host.locator("#pointLog li").first().locator("[data-undo]").click();
  await expect(sbRow(host, "Owls").locator(".tot")).toHaveText("3");
  await expect(host.locator("#pointLog li").first()).toContainText("Undo: R1: set total to 12");
  await expect(host.locator("#pointLog li.undone")).toHaveCount(1);

  await host.click("#resetScores");
  await expect(sbRow(host, "Owls").locator(".tot")).toHaveText("0");
  await expect(sbRow(host, "Foxes").locator(".tot")).toHaveText("0");
  await expect(sbRow(host, "Foxes")).not.toContainText("8");
  await expect(host.locator("#roundChips [data-round]")).toHaveCount(1); // rounds stay
});

test("scoreboard: CSV export has the table and the log", async ({ browser }) => {
  const { host } = await startScoreboard(browser, ["Owls", 'The "Quoted" Team']);
  await addRound(host, "Music, part 1");
  await sbPts(host, "Owls").fill("4");
  await sbPts(host, "Quoted").fill("9");
  await host.click("#awardBtn");
  await expect(host.locator("#pointLog li")).toHaveCount(2);

  const [download] = await Promise.all([host.waitForEvent("download"), host.click("#logCsv")]);
  expect(download.suggestedFilename()).toMatch(/^scoreboard-[A-Z]{4}\.csv$/);
  const csv = require("fs").readFileSync(await download.path(), "utf8");
  expect(csv[0]).toBe("\uFEFF"); // tells Excel it's UTF-8
  const lines = csv.slice(1).split("\n");
  expect(lines[0]).toBe('"team","Music, part 1","other","total"');
  expect(lines[1]).toBe('"The ""Quoted"" Team","9","0","9"'); // ranked best first
  expect(lines[2]).toBe('"Owls","4","0","4"');
  expect(csv).toContain('"time","team","change","total","reason","undone"');
  expect(csv).toMatch(/"Owls","4","4","Music, part 1",""/);
});

test("scoreboard: presenter view switches follow the host", async ({ browser }) => {
  const { host, code } = await startScoreboard(browser, ["Owls", "Foxes", "Hares"]);
  await addRound(host, "Finals");
  await sbPts(host, "Hares").fill("3");
  await sbPts(host, "Foxes").fill("3");
  await host.click("#awardBtn");
  const display = await openPresenter(browser, code);

  // Ties share a rank.
  const ranks = display.locator(".break-board .rank");
  await expect(ranks).toHaveText(["1", "1", "3"]);

  for (const [screen, check] of [
    ["hidden", () => expect(display.locator("#stage")).toContainText("Scores coming up")],
    ["rounds", () => expect(display.locator(".sb-grid")).toBeVisible()],
    ["standings", () => expect(display.locator(".break-board li")).toHaveCount(3)],
  ]) {
    await host.click(`#screenTabs [data-screen="${screen}"]`);
    await expect(host.locator(`#screenTabs [data-screen="${screen}"]`)).toHaveClass(/active/);
    await check();
  }
  // Hidden keeps the round title but no scores.
  await host.click('#screenTabs [data-screen="hidden"]');
  await expect(display.locator(".break-title")).toHaveText("Finals");
  await expect(display.locator("#stage")).not.toContainText("Owls");

  // A presenter opened later starts on the right view.
  const late = await openPresenter(browser, code);
  await expect(late.locator("#stage")).toContainText("Scores coming up");
});

test("scoreboard: another browser can't control it; ending it tells the presenter", async ({ browser }) => {
  const { host, code } = await startScoreboard(browser, ["Owls"]);
  const display = await openPresenter(browser, code);

  const stranger = await (await browser.newContext()).newPage();
  await stranger.goto(`/scoreboard?code=${code}`);
  await expect(stranger.locator("#notHost")).toBeVisible();
  await expect(stranger.locator("#app")).toBeHidden();

  // The start page offers the way back, and it lands on the scoreboard page.
  await host.goto("/");
  await host.click("#myRooms a");
  await host.waitForURL(/\/scoreboard\?code=/);
  await expect(host.locator("#conn")).toContainText("Live");

  await host.click("#endBtn");
  await expect(host.locator("#notHost h1")).toHaveText("Scoreboard ended");
  await expect(display.locator("#pickErr")).toContainText("ended");
});

test("a game room's scoreboard URL goes back to the normal host page", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  await host.goto(`/scoreboard?code=${code}`);
  await host.waitForURL(/\/host\?code=/);
  await expect(host.locator("#lobbyPanel")).toBeVisible();
});

test("hidden scores stay off the presenter and phones until the final results", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  const names = ["Alice", "Bob", "Cara", "Dev"];
  const phones = {};
  for (const n of names) phones[n] = await joinPlayer(browser, code, n);
  const tv = await openPresenter(browser, code);
  await startGame(host);

  await host.check("#hideScores");
  // Bob 20, Cara 15, Alice 10, Dev 5
  const clicks = { Alice: 2, Bob: 4, Cara: 3, Dev: 1 };
  for (const [n, k] of Object.entries(clicks)) {
    for (let i = 0; i < k; i++) await hostRow(host, n).locator('[data-act="plus"]').click();
  }
  await expect(hostRow(host, "Bob").locator(".score")).toHaveText("20"); // the host still sees scores

  await expect(tv.locator(".board > h2")).toHaveText("Players");
  await expect(tv.locator("#board .sc")).toHaveCount(0);
  await expect(tv.locator("#historyBox")).toBeHidden();
  await expect(phones.Bob.locator("#myScore")).toHaveText("?");
  await expect(phones.Bob.locator("#myRank")).toHaveText("Scores are secret");

  await switchMode(host, "break");
  await expect(tv.locator(".break-board")).toHaveCount(0);
  await expect(phones.Alice.locator("#stage")).toContainText("Scores are secret");

  // End the game: nothing gives the top 3 away, not even who came 4th.
  await switchMode(host, "final");
  await expect(host.locator("#finalPanel")).toBeVisible();
  await expect(host.locator("#finalNext")).toHaveText("Reveal 3rd place");
  await expect(tv.locator(".pod-q")).toHaveCount(3);
  await expect(tv.locator(".final-rest")).toHaveCount(0);
  for (const n of ["Bob", "Dev"]) {
    await expect(phones[n].locator("#stage")).toContainText("Watch the screen!");
    await expect(phones[n].locator(".break-board")).toHaveCount(0);
  }

  await host.click("#finalNext");
  await expect(tv.locator(".pod-col.r3")).toContainText("Alice");
  await expect(phones.Alice.locator("#stage")).toContainText("You finished 3rd");
  await host.click("#finalNext");
  await expect(tv.locator(".pod-col.r2")).toContainText("Cara");
  await expect(host.locator("#finalNext")).toHaveText("Reveal the winner");
  await expect(tv.locator("#stage")).toContainText("And the winner is");
  await expect(tv.locator(".podium")).not.toContainText("Bob");
  await expect(tv.locator(".final-rest")).toHaveCount(0);
  await expect(phones.Dev.locator("#stage")).toContainText("Watch the screen!");

  await host.click("#finalNext");
  await expect(tv.locator(".final-winner")).toContainText("Bob wins!");
  await expect(tv.locator(".final-rest")).toContainText("Dev");
  await expect(phones.Dev.locator("#stage")).toContainText("You finished 4th");
  await expect(phones.Bob.locator("#stage")).toContainText("You won!");
  await expect(phones.Bob.locator("#myScore")).toHaveText("20");
  await expect(host.locator("#finalNext")).toBeDisabled();
});

test("locking the room stops new contestants but keeps the ones already in", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  const alice = await joinPlayer(browser, code, "Alice");
  const tv = await openPresenter(browser, code);
  await expect(tv.locator(".joinbox")).toBeVisible();

  await host.click("#lockBtn");
  await expect(host.locator("#lockBtn")).toContainText("unlock");
  await expect(tv.locator("#lockedBox")).toBeVisible();
  await expect(tv.locator(".joinbox")).toBeHidden();

  const late = await (await browser.newContext({ viewport: { width: 400, height: 800 } })).newPage();
  await late.goto(`/play?code=${code}`);
  await late.fill("#name", "Bob");
  await late.click("#joinBtn");
  await expect(late.locator("#joinErr")).toContainText("locked");

  await alice.reload(); // someone already in can still get back in
  await expect(alice.locator("#myName")).toHaveText("Alice");
  await startGame(host);
  await expect(hostRow(host, "Alice")).toBeVisible();

  await host.click("#lockBtn");
  await expect(tv.locator(".joinbox")).toBeVisible();
  await late.click("#joinBtn");
  await expect(late.locator("#myName")).toHaveText("Bob");
});

// --- many players, busy rooms ------------------------------------------------------

// Joins without opening a page for each contestant.
async function joinMany(page, code, names) {
  for (const name of names) {
    const res = await page.request.post("/api/join", { data: { code, name } });
    expect(res.ok()).toBe(true);
  }
}

// How many of these elements are not completely visible inside box.
const cutOff = (page, selector, box) => page.evaluate(([selector, box]) => {
  const b = document.querySelector(box).getBoundingClientRect();
  return [...document.querySelectorAll(selector)].filter((el) => {
    const r = el.getBoundingClientRect();
    return !r.height || r.top < b.top - 1 || r.left < b.left - 1 || r.right > b.right + 1 || r.bottom > Math.min(b.bottom, innerHeight) + 1;
  }).length;
}, [selector, box]);

for (const [width, height] of [[1280, 720], [1920, 1080]]) {
  test(`presenter at ${height}p: nothing is cut off with 24 players`, async ({ browser }) => {
    const { host, code } = await startRoom(browser);
    const names = Array.from({ length: 24 }, (_, i) => (i % 5 ? `Player ${i + 1}` : `Bartholomew ${i + 1}`));
    await joinMany(host, code, names);
    const tv = await openPresenter(browser, code);
    await tv.setViewportSize({ width, height });
    const allVisible = async (selector, count, others, box = "#stage") => {
      await expect(tv.locator(selector)).toHaveCount(count);
      await expect.poll(() => cutOff(tv, `${selector}, ${others}`, box)).toBe(0);
    };
    await allVisible("#stage .lobby-names li", 24, ".break-title");

    await startGame(host);
    await host.evaluate(() => Promise.all(state.players.map((p, i) => act("setScore", { playerId: p.id, score: 200 - i }))));
    await expect(tv.locator("#board .sc").last()).toHaveText("177");
    await allVisible("#board li", 24, ".board > h2, .board summary", ".board");

    await switchMode(host, "lockin");
    await host.click("#liStart");
    await expect(tv.locator("#stage .timer")).toBeVisible();
    await allVisible("#stage .lobby-names li", 24, "#stage .sub, #stage .timer, #stage .count");

    await switchMode(host, "break");
    await allVisible("#stage .break-board li", 24, ".break-title");

    await switchMode(host, "final");
    await host.click("#finalAll");
    await expect(tv.locator(".final-winner")).toContainText("Bartholomew 1 wins!");
    await allVisible("#stage .final-rest li", 21, ".break-title, .final-winner, .pod-col");
  });
}

test("host: clicks count while updates pour in, and buttons stay where they are", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  await host.setViewportSize({ width: 1440, height: 900 });
  const alice = await joinPlayer(browser, code, "Alexandra");
  await joinMany(host, code, ["Bob"]);
  await startGame(host);

  // A tag appearing on Alexandra's row doesn't move Bob's buttons.
  const bobsButton = hostRow(host, "Bob").locator('[data-act="plus"]');
  const before = await bobsButton.boundingBox();
  await buzzBtn(alice).click();
  await expect(hostRow(host, "Alexandra").locator(".tag")).toHaveText("#1");
  expect(await bobsButton.boundingBox()).toEqual(before);

  // The page is redrawn every 30 ms, much faster than anyone clicks.
  await host.evaluate(() => { let n = 0; setInterval(() => act("setPoints", { points: 10 + (n++ % 2), penalty: 5 }), 30); });
  await host.mouse.move(before.x + before.width / 2, before.y + before.height / 2);
  for (let i = 0; i < 5; i++) {
    await host.mouse.down();
    await host.waitForTimeout(100);
    await host.mouse.up();
  }
  await expect(hostRow(host, "Bob").locator(".score")).toHaveText("25");
});

test("a slow presenter screen skips to the latest scores instead of falling behind", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  await joinMany(host, code, ["Alice"]);
  await startGame(host);
  const tv = await openPresenter(browser, code);
  await expect(tv.locator("#board .sc")).toHaveText("0");

  // Drawing takes 0.1 s, and the page is busy (waiting for /busy) until all 20 changes have been made.
  let finish;
  const made = new Promise((ok) => (finish = ok));
  await tv.route("**/busy", async (route) => { await made; await route.fulfill({ body: "" }); });
  const busy = tv.evaluate(() => {
    window.draws = 0;
    const draw = renderBoard;
    renderBoard = (s) => { draws++; draw(s); const end = performance.now() + 100; while (performance.now() < end); };
    const wait = new XMLHttpRequest();
    wait.open("GET", "/busy", false);
    wait.send();
  });
  await host.evaluate(async () => { for (let i = 1; i <= 20; i++) await act("setScore", { playerId: state.players[0].id, score: i }); });
  finish();
  await busy;
  await expect(tv.locator("#board .sc")).toHaveText("20");
  expect(await tv.evaluate(() => draws)).toBeLessThan(10);
});

test("no page needs the internet, and the QR codes are there", async ({ browser, baseURL }) => {
  const { host, code } = await startRoom(browser);
  const sb = await startScoreboard(browser);
  const elsewhere = [];
  const ctx = await browser.newContext({ storageState: await host.context().storageState() });
  ctx.on("request", (r) => { if (!r.url().startsWith(baseURL) && /^http/.test(r.url())) elsewhere.push(r.url()); });
  for (const path of ["/", `/host?code=${code}`, `/play?code=${code}`, `/display?code=${code}`, `/scoreboard?code=${sb.code}`]) {
    const page = await ctx.newPage();
    await page.goto(path);
    if (/host|display/.test(path)) await expect(page.locator("#qr svg")).toBeVisible();
    await page.close();
  }
  expect(elsewhere).toEqual([]);
});

test("contestant on a keyboard: Ctrl+C doesn't answer C, and answering doesn't wind the clock back", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  const alice = await joinPlayer(browser, code, "Alice");
  await startGame(host);
  await switchMode(host, "mc");
  await host.click("#mcStart");
  const clock = alice.locator("#stage .timer-num");
  await expect(clock).toHaveText("8"); // of 10 seconds

  await alice.keyboard.press("Control+c");
  await alice.keyboard.press("Meta+a");
  await expect(alice.locator(".choice.selected")).toHaveCount(0);
  // The server's reply is slow, so this is what the phone shows by itself.
  await alice.route("**/api/player", async (route) => { await new Promise((ok) => setTimeout(ok, 1500)); await route.continue(); });
  await alice.keyboard.press("c");
  await expect(alice.locator('[data-choice="C"]')).toHaveClass(/selected/);
  expect(+(await clock.textContent())).toBeLessThanOrEqual(8);
  await expect(hostRow(host, "Alice").locator(".tag")).toHaveText("C");
});

test("expert round: R resets the buzzers even from the owner dropdown, without picking Rob", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  await joinMany(host, code, ["Alice", "Rob"]);
  await startGame(host);
  await switchMode(host, "hard");
  await host.selectOption("#ownerSelect", { label: "Alice" });
  await expect(hostRow(host, "Alice").locator(".tag")).toHaveText("OWNER");
  await host.click("#buzzToggle");
  await expect(host.locator("#buzzStatus")).toHaveText("Buzzers locked");

  await host.focus("#ownerSelect");
  await host.keyboard.press("r");
  await expect(host.locator("#buzzStatus")).toHaveText("Buzzers open");
  await expect(host.locator("#ownerSelect option:checked")).toHaveText("Alice");
  await expect(hostRow(host, "Alice").locator(".tag")).toHaveText("OWNER");
});

test("CSV export: a name can't become a spreadsheet formula", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  await joinMany(host, code, ["=1+1", "Zoë"]);
  await startGame(host);
  await hostRow(host, "=1+1").locator('[data-act="minus"]').click();
  await hostRow(host, "Zoë").locator('[data-act="plus"]').click();
  await expect(host.locator("#pointLog li")).toHaveCount(2);
  const [download] = await Promise.all([host.waitForEvent("download"), host.click("#logCsv")]);
  const csv = require("fs").readFileSync(await download.path(), "utf8");
  expect(csv[0]).toBe("\uFEFF"); // tells Excel it's UTF-8
  expect(csv).toContain(`"'=1+1","-5","-5","Host adjustment"`); // the name is marked as text, the numbers stay numbers
  expect(csv).toContain('"Zoë","5","5","Host adjustment"');
});

test("presenter: the side scoreboard goes back to one column when players leave", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  await joinMany(host, code, Array.from({ length: 30 }, (_, i) => `P${i + 1}`));
  const tv = await openPresenter(browser, code);
  await tv.setViewportSize({ width: 1920, height: 1080 });
  await startGame(host);
  const columns = () => tv.evaluate(() => new Set([...document.querySelectorAll("#board li")].map((li) => Math.round(li.getBoundingClientRect().left))).size);
  await expect(tv.locator("#board li")).toHaveCount(30);
  await expect.poll(columns).toBe(2);
  await host.evaluate(() => Promise.all(state.players.slice(4).map((p) => act("kick", { playerId: p.id }))));
  await expect(tv.locator("#board li")).toHaveCount(4);
  await expect.poll(columns).toBe(1);
});

test("expert round: a contestant whose buzz was taken over can buzz again", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  const alice = await joinPlayer(browser, code, "Alice");
  const bob = await joinPlayer(browser, code, "Bob");
  await startGame(host);
  await switchMode(host, "hard");
  await host.evaluate(() => act("setOwner", { playerId: state.players[0].id }));
  await expect(buzzBtn(bob)).toContainText("BUZZ");

  // Two taps can't be timed to cross on the server. So Bob's is accepted here, and
  // as after a takeover, it's in none of the updates that follow.
  await bob.route("**/api/player", async (route) => {
    if (route.request().postDataJSON().action !== "buzz") return route.continue();
    const version = await bob.evaluate(() => state.version);
    await route.fulfill({ json: { ok: true, version: version + 1 } });
  });
  await buzzBtn(bob).click();
  await expect(bob.locator("#stage")).toContainText("Buzzing…"); // until an update is new enough to tell
  await bob.unroute("**/api/player");

  await buzzBtn(alice).click();
  await expect(bob.locator("#stage")).toContainText("Alice");
  await host.evaluate(() => act("buzzWrong", { playerId: state.buzzer.current }));
  await expect(buzzBtn(bob)).toContainText("BUZZ");
  await buzzBtn(bob).click();
  await expect(buzzBtn(bob)).toContainText("STEAL!");
});

test("final results: a correction can leave only the places below the podium to reveal", async ({ browser }) => {
  const { host, code } = await startRoom(browser);
  await joinMany(host, code, ["Win", "Zoe", "Xan", "Yas", "Dan"]);
  const tv = await openPresenter(browser, code);
  await startGame(host);
  await host.evaluate(() => Promise.all([40, 30, 20, 20, 10].map((score, i) => act("setScore", { playerId: state.players[i].id, score }))));
  await switchMode(host, "final");
  await host.click("#finalNext");
  await expect(host.locator("#finalNext")).toHaveText("Reveal 2nd place");
  await host.click("#finalNext");
  await expect(host.locator("#finalNext")).toHaveText("Reveal the winner");
  await host.evaluate(() => act("setScore", { playerId: state.players[0].id, score: 5 }));
  await expect(host.locator("#finalNext")).toHaveText("Reveal the rest");
  await expect(tv.locator(".final-winner")).toContainText("Zoe wins!");
  await expect(tv.locator(".final-rest li")).toHaveCount(0);
  await host.click("#finalNext");
  await expect(tv.locator(".final-rest li")).toHaveCount(2);
  await expect(host.locator("#finalNext")).toHaveText("All announced");
});
