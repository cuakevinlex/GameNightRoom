# Game Night Room

A real-time game night web app. The host starts a room, contestants join on their phones with a room code, and an optional presenter screen shows the action on a TV or projector.

- **Backend:** Go 1.27, standard library only. `main.go` wires up `internal/game` (rules and state), `internal/server` (HTTP, SSE, CORS) and `web` (the embedded frontend). Live updates use Server-Sent Events.
- **Frontend:** plain HTML, CSS and JavaScript in `web/static/`, with no framework and no build step. The Archivo font (`web/static/fonts/`, SIL Open Font License) and the QR code library (`web/static/vendor/`, MIT License) are bundled, so everything works offline on a LAN. The files are embedded in the Go binary, but you can also host them separately (for example on Cloudflare Pages).

## Test locally

With Go 1.27 or newer installed:
```bash
go run .                 # http://localhost:8000
go run . -port 3000      # or: PORT=3000 go run .
```

Without Go installed, use Docker:
```bash
docker build -t gamenight .
docker run --rm -p 8000:8000 gamenight
```

Open `http://localhost:8000` and click **Start a new room**. Phones on the same Wi-Fi can join using `http://<your-computer's-LAN-IP>:8000`. With `go run`, the server prints that address on startup.

To get a single binary to copy to a server: `CGO_ENABLED=0 go build -o gamenight .`

### Keeping rooms across restarts

Add `-state <file>` (or set `STATE_FILE`) and the server saves every room to that JSON file, at most once a second and once more when it stops (Ctrl+C or `docker stop`). On the next start it loads them again. Phones, the host page and the presenter screen reconnect by themselves, because the file keeps the tokens their browsers hold.
```bash
go run . -state data/rooms.json
make run                 # Docker: saves to ./data/rooms.json, already set up
```
- **What's kept:** players, scores, avatars, the point log (Undo still works), all settings, removed players, the room lock, hidden scores, the mode, final-results progress and scoreboard rounds.
- **What isn't:** a question in progress. After a restart the buzzer queue is empty, a multiple-choice question has to be started again, and a lock-in countdown has stopped.
- Rooms idle for 12 hours are dropped as usual, also when loading.
- The file holds the room secrets (host and player tokens), so keep it on the machine running the server. `data/` is git-ignored. Delete the file to start with no rooms.
- If the file can't be read (for example it was edited by hand and broken), the server refuses to start rather than overwrite it, and says so. It also refuses to start if it can't write the file, so you find out before the game and not after.

## The three views

| View | URL | Who |
|---|---|---|
| **Host** | `/` → "Start a new room" → `/host?code=ABCD` | Whoever creates the room. Only that browser can control it. |
| **Contestant** | `/play?code=ABCD` (or scan the QR code) | Players. They enter a name and play. |
| **Presenter** | `/display?code=ABCD` | A TV or projector. Read-only: shows the buzz winner, the question, the scoreboard and the latest point changes. |

### Scoreboard only (normal trivia nights)
On the start page, **Just keep score** opens a scoreboard room at `/scoreboard?code=ABCD`. Nobody joins on a phone; you type everything in.
- **Teams:** type team names, one per line, and press **Add teams**. In the score table, click a name to rename the team, or ✕ to remove it.
- **Rounds:** type a round name (for example "Music") and press **Add round**. If you leave the name empty it's called "Round 3" and so on. The new round becomes the current one. Click an earlier round's button to go back and correct it.
- **Points:** type each team's points for the current round and press **Add points** or Enter. Empty boxes are skipped, and negative numbers take points away. `−1` / `+1` change a score straight away. Click a total to set it exactly.
- **Score table:** one column per round plus the total. Every change also goes into the point log, labelled with its round, so you can **Undo** it. **Export CSV** downloads the final table followed by the whole log.
- **Presenter screen:** open `/display?code=ABCD` as usual. It shows the current round's name above one of three views, which you pick on the host page: **Standings** (a big ranked list), **Round by round** (the full table), or **Hide scores**, which keeps the screen on "Scores coming up…" while you mark answers. The server doesn't send the scores to that page meanwhile.

### Host controls
- **Waiting room:** a new room opens in a waiting room. Contestants join and see who else is in; the presenter screen lists them under the join code. Press **Start game** once everyone is in, then the mode tabs appear (play starts in Buzzer mode). Late arrivals can still join after the start.
- **Avatars:** every contestant gets a random cartoon face when they join. On their phone they can change the face (human, alien, cat, dog, bear, frog, robot), hair or hat, eyes or glasses, mouth, and pick any skin and hair/hat colour. Looks can only be changed in the waiting room or during a break. The avatar appears beside the player's name on the host page, the scoreboard and the presenter screen, and large above the name of whoever buzzed in. The drawings are built into the app (`web/static/avatar.js`), so they work offline.
- **Mode:** switch between Buzzer, Expert round, Multiple choice and Lock in at any time.
- **Removing a player:** `✕` removes a contestant, and they can't join the room again under the same name or from the same phone or browser. They're listed under **Removed** below the players, and **Let back in** lifts the block. There are no accounts, so someone determined could still get in with a new name from a private window.
- **Lock room:** **Lock room** in the top bar stops anyone new joining. They get "This room is locked". Players already in can still reload or reconnect. The presenter screen swaps the join code and QR for "🔒 Room locked". Click again to unlock.
- **Hide scores:** tick **Hide scores from presenter & phones** under the player list to keep the standings secret. The presenter screen then lists players without scores or ranks, with no point history. Phones show `?` for the score, and a break shows names only. You still see every score on the host page. The server leaves the scores out of what it sends, so they can't be found in the page either.
- **Final results (ending the game):** the **Final results** tab ends the game and announces the winners. Buzzing and answering stop.
  - At first nothing gives the top 3 away. The podium shows a `?` for each place, and nobody below the podium is listed yet, so you can't work out the top 3 from who's missing. A tie shows only when that place is revealed.
  - **Reveal 3rd place**, then **2nd**, then **Reveal the winner** announces one place at a time, with a fanfare. Everyone from 4th down appears after the winner. **Reveal all** shows the rest at once. Tied scores share a place.
  - Each phone says "Watch the screen!" until that player's place is announced, then shows it ("You won!", "You finished 2nd"). Every phone shows the same thing beforehand, so a phone can't tell its owner they made the top 3.
  - The final results show scores even when scores are hidden. You can still correct scores here; that never announces anyone by itself, or takes back a place that's already out. Picking another mode goes back to the game, and coming back to Final results starts the announcement again. **End room** closes the room for good.
- **Points:** set the amount for a correct answer (`+`) and the penalty for a **wrong answer** (`−`, default 5). The penalty applies to wrong buzzer answers and to wrong multiple-choice picks.
- **Per player:** `−5`, `+1` to `+4` and `+5` buttons. Click a score to type an exact value. `✕` removes a player.
- **Point log:** every score change is recorded with the time, player, amount, reason (for example "Expert round: steal" or "Multiple choice Q3: picked B (answer was C)") and new total.
  - **Undo** takes a change back by adding the opposite change, so the log stays complete.
  - **Export CSV** downloads the whole log.
  - The presenter screen has a **Point history** panel under the scoreboard. It starts collapsed; click its heading (or press **H**) to show or hide it, and the screen remembers your choice. Contestants don't see the log.
- **Buzzer mode:** the first person to buzz shows up big, and everyone after them is queued with their time gap.
  - **Correct** awards points and locks the buzzers.
  - **Wrong, next** applies the penalty and moves to the next person in the queue.
  - **Reset & open** starts a fresh round.
  - **Lock** stops early buzzing. **Open buzzers** after a correct answer starts a fresh round.
  - Keyboard shortcuts: **R** reset, **C** correct, **W** wrong.
  - **Answer timer:** set **Answer time** in seconds (default 10; 0 turns it off). It can't be changed once someone has buzzed: **Reset** first (or wait for a correct answer).
    - The countdown starts for whoever is answering and restarts for the next person after **Wrong, next**.
    - It shows on the host screen, the presenter screen and the players' phones, with a beep for each of the last 5 seconds (in every timed mode).
    - Tick **Buzzer: auto-wrong when time's up** to mark the answer wrong automatically and move on. Otherwise it shows "TIME'S UP!" and you judge.
- **Expert round:** the buzzer with a round owner. It is a separate mode; plain Buzzer mode is unchanged.
  - Pick who owns the round with **Round owner**, or **Set owner** next to a player. Once someone has buzzed, the owner can't be changed or removed until the round is reset or answered correctly.
  - **One buzzer at a time:** while someone is answering, nobody else can buzz.
    - A wrong answer reopens the buzzer for everyone else. The person who got it wrong is locked out until you **Reset**.
    - A correct answer locks the buzzers.
  - The owner gets **+5** for a correct answer.
  - If anyone else buzzes first, `steal.mp3` plays and that player gets **+10** if correct. A correct answer from any non-owner (for example after the owner was wrong) counts as a steal.
  - Any wrong answer, from the owner or a stealer (including running out of time with auto-wrong on), costs **−5**.
  - All three values are adjustable in the Expert round controls. The −5 is separate from plain Buzzer mode's **Wrong answer** setting.
  - **Buzzers stay locked until you pick an owner**, including after the owner is removed.
- **Multiple choice:** read the question out, set the **Number of choices** slider (A–B up to A–G), then **Start question**.
  - Contestants get one coloured button per letter.
  - **Answer timer:** the same **Answer time** setting counts down on every screen, and answers lock automatically when it runs out. **Reopen answers** restarts it, and 0 turns it off. It can't be changed between **Start** and **Reveal**.
  - **One answer only:** tick this so each contestant's first tap is final. Otherwise they can change their pick until answers lock.
  - You see the answers live.
  - **Lock answers** stops changes.
  - **Reveal X** shows the answer everywhere. Right picks get the correct-answer points, wrong picks lose the wrong-answer penalty, and no answer costs nothing.
  - Revealed the wrong letter? Press **Reveal** for the right one. The points for that question are taken back and it's scored again.
- **Lock in:** a countdown for questions answered off the app (on paper or out loud, as at a trivia night). Nothing is picked and no points are given, so score with the player buttons.
  - Set the **Time** from 15 seconds to 10 minutes (or tap a preset: 30s, 1m, 2m, 3m, 5m, 10m), then **Start countdown**. The time can't be changed while it runs.
  - Each contestant taps **I'm done** when they have their answer, and can undo it while the clock runs.
  - The countdown (shown as m:ss above a minute) ends as soon as everyone has locked in, when time runs out, or when you press **End now**. The presenter screen shows the timer and ticks off each name as they lock in.
  - Removing the last player you were waiting for also ends it. Switching to another mode stops the countdown.

## Tests

Everything runs in Docker, so you don't need Go or Node installed:

```bash
make test   # Go unit tests (game rules + HTTP/SSE/CORS), with the race detector
make e2e    # browser end-to-end tests: host, contestants and presenter in real Chromium
make check  # both
```

- **On GitHub:** `.github/workflows/test.yml` runs `make test` and `make e2e` on every pull request and every push to `main`. If the browser tests fail, the Playwright results are attached to the run. Dependabot (`.github/dependabot.yml`) checks weekly for a newer Go image in the `Dockerfile`, a newer Playwright and Go module updates, and monthly for the workflow's actions. Its PRs run the same tests. The unit tests use the Go version from the `Dockerfile`, so one bump updates everything.
- **Unit tests:** `internal/game/*_test.go` (rules, scoreboard, lock in, saving and loading), `internal/server/server_test.go` and `main_test.go` (stopping the server loses nothing).
- **End-to-end tests:** `e2e/tests/gamenight.spec.js`. `e2e/run.sh` builds the app image, starts it, and runs Playwright against it.
  - To test an already-running server instead, use `cd e2e && npm ci && npx playwright install chromium && BASE_URL=http://localhost:8000 npx playwright test`.

## Hosting on Cloudflare

### Option A: everything through one Tunnel (simplest)
The Go binary serves both the pages and the API, so one tunnel covers everything. You need a domain on Cloudflare; `quiz.example.com` below stands for an address on it.
```bash
# once
cloudflared tunnel login
cloudflared tunnel create gamenight
cloudflared tunnel route dns gamenight quiz.example.com

# every time
./gamenight &                                          # or the Docker image
cloudflared tunnel run --url http://localhost:8000 gamenight
```
Leave `web/static/config.js` as it is.

Don't use a quick tunnel (`cloudflared tunnel --url …`, which gives you a `trycloudflare.com` address). According to Cloudflare's documentation those don't support Server-Sent Events, which every page here needs for its live updates.

### Option B: frontend on Cloudflare Pages, backend through a Tunnel
1. **Backend:** run the Go server with the Pages site's address allowed to call it:
   ```bash
   ALLOWED_ORIGINS=https://gamenight.pages.dev ./gamenight -api-only
   # several sites: ALLOWED_ORIGINS=https://gamenight.pages.dev,https://quiz.example.com
   ```
   Expose it with a tunnel, for example at `https://gamenight-api.example.com`.
2. **Frontend:** in `web/static/config.js`, set
   ```js
   window.GAMENIGHT_API = "https://gamenight-api.example.com";
   ```
   Then deploy the **`web/static/` folder** as the Pages site. There's no build command, and the output directory is `web/static`. Pages serves `host.html` at `/host`, `play.html` at `/play`, and so on, which is what the app expects.

Notes for Cloudflare:
- The server pings every live connection every 15 seconds. That keeps them under Cloudflare's 100-second idle timeout.
- Run **one** backend instance. Rooms live in memory, so restarting the backend ends every room unless you run it with `-state` (see [Keeping rooms across restarts](#keeping-rooms-across-restarts)). Rooms idle for 12 hours are cleaned up automatically.
- QR codes and join links point to whichever site served the page, which is the Pages URL in option B.

## Notes
- Buzz order is decided by when each buzz **arrives at the server**.
- The presenter screen fits everyone on one screen: with many players, lists go into columns and the text gets smaller. That works up to about 100 players. With more, the last names can be cut off.
- The dot next to a player on the host page turns grey when their phone disconnects. If the phone just drops off the Wi-Fi, that takes up to a minute.
- A server holds at most 5,000 rooms. When it's full, a new room replaces the oldest one that nobody has joined or has open.
- In testing, 300 players connected at once and buzzing at the same moment were all handled with no errors.
