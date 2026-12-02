# Tic-tac-toe template

A playable two-player game built on mtplay: a Go server that reuses the
framework's lobby, Elo matchmaking and turn-based sessions, and a Phaser 3
browser client. One binary serves the page and `/ws` on one port.

## Quick start

Needs Go and Node.js (npm). From the repo root:

```bash
cd template/client
npm ci && npm run build      # builds the client into static/dist
cd ../..
go run ./template/cmd/tictactoe   # http://localhost:18080
```

Open http://localhost:18080 in two browser windows (or two browsers), enter a
name in each, and press **Find match** in both. `ADDR` changes the listen
address (default `:18080`); `ALLOWED_ORIGINS` adds browser origins allowed
besides same-origin pages; `TURN_TIMEOUT` sets the time per move (default
`60s`, a negative value for no limit). `MAX_CONNS`, `MAX_CONNS_PER_IP` and
`CLIENT_IP_HEADER` cap open connections as the root README's Configuration
section says; behind a reverse proxy, set `CLIENT_IP_HEADER`.

For client work with hot reload, run the Go server as above and `npm run dev`
in `template/client`; Vite forwards `/ws` to port 18080.

### Docker

`template/Dockerfile` builds the client and the server into one image. Run it
from the repo root, since the server imports the framework's packages:

```bash
docker build -f template/Dockerfile -t mtplay-tictactoe .
docker run -p 8080:8080 mtplay-tictactoe   # http://localhost:8080
```

The image listens on `:8080` (`ADDR` is set there); the other variables work
as above.

## Start a new game from it

Copy this folder to the repo root under a new name, and drop the build
output that `npm ci` and the build recreate:

```bash
cp -r template chess
rm -rf chess/client/{node_modules,static/dist,.tmp,test-results}
```

It imports mtplay's `internal/` packages, so it must stay inside this Go
module, and at the same depth as `template/`, because `client/buf.gen.yaml`
reads the schema from `../../proto`. Then, in the copy (paths below are
inside `chess/`):

1. Replace `tictactoe/` with your rules: a `game.Game` (`Apply`, `State`,
   `Result`) and a `game.Factory`. The session already handles turn order,
   the turn clock, resignation, disconnects (the opponent wins by forfeit),
   ratings, game over, and a panic in your code (that game ends with an
   error; the server keeps running).
2. Rename `cmd/tictactoe/` (for example to `cmd/chess/`). In its `main.go`,
   change the imports `github.com/tiennm99dev/mtplay/template/client` and
   `.../template/tictactoe` to your copy's `client` and rules packages, and
   pass your factory; otherwise the binary still embeds the template's client
   and rules. Its integration test (`main_test.go`) plays tic-tac-toe, so
   rewrite it for your rules.
3. Pick a free port so the copy and the template can run side by side, and
   set it in all three places: `defaultAddr` in the command's `main.go`, the
   `/ws` proxy target in `client/vite.config.js`, and `PORT` in
   `client/test/e2e/settings.js`.
4. In `client/playwright.config.js`, change `../cmd/tictactoe` in
   `webServer.command` to the renamed command, and the binary name if you
   like. Change `name` in `client/package.json` and the paths in `Dockerfile`
   (`template/` becomes `chess/`).
5. In `client/`, keep `protocol.js` and `connection.js`; change
   `game-state.js` (how your `GameState.state` JSON maps to the screen) and
   `board-scene.js` (drawing), the action you send in `protocol.place`, and
   the tests in `test/`.
6. In the root `go.mod`, add an `ignore` line for the new
   `client/node_modules` (`ignore ./chess/client/node_modules`), so `go`
   commands on `./...` skip Go files shipped in npm packages.
7. In the root `.dockerignore`, add the copy's build output next to the
   template's lines: `chess/client/node_modules`, `chess/client/static/dist`,
   `chess/client/.tmp`, `chess/client/test-results` and
   `chess/client/playwright-report`. Otherwise `COPY chess/client/ ./` in
   the Dockerfile copies the host's `node_modules` (glibc native builds) over
   the image's fresh `npm ci` on Alpine (musl), and the client build can fail.

## Flow

The client follows the framework's protocol (see the root README):
`Welcome` → `JoinLobbyRequest` (sets your name, shows the lobby and chat) →
`QueueRequest` → `MatchFound` → `GameState` / `GameAction` turns →
`GameOver` → **Play again** queues once more, clearing the last game's board
and opponent while it searches.

During a game the page counts down the time the player to move has left,
from `GameState.turn_time_left_ms`; whoever runs out loses. **Resign** sends
`ResignRequest` and gives the game to the opponent, on either player's turn.
If the opponent leaves mid-game, you win by forfeit. The page explains each
of these from `GameOver.cause` (the generated `EndCause` enum), not from the
reason text, which a game may set to anything. After each game the lobby
gets `PlayerUpdated` for both players, so every lobby list shows the new
ratings. If the server drops a queue request over its rate limit, the 429
names it in `Error.request_field` and the page leaves the search.

A move is `GameAction{action_type: "place", data: [cell]}` with cell 0-8 row
by row; the first player in `MatchFound` plays X and moves first.
`GameState.state` is JSON: `{"board":[1,0,0,0,2,0,0,0,0],"players":["1","2"],"winLine":[0,1,2]}`,
where 1 is X, 2 is O and `winLine` appears once someone wins.

## Layout

```
cmd/tictactoe/        Server: rules and client passed to server.New, integration test
tictactoe/            Game rules (game.Game) and their unit tests
client/
  embed.go            Embeds static/dist into the Go binary
  descriptor_test.go  Checks src/gen matches the Go protobuf code
  index.html          Page: name form, status, lobby chat, footer
  src/protocol.js     Protobuf encode/decode (@bufbuild/protobuf)
  src/connection.js   WebSocket wrapper
  src/game-state.js   Pure state reducer and view helpers
  src/board-scene.js  Phaser scene that draws the board
  src/main.js         Wires it all together
  src/gen/            Generated from ../../proto by protoc-gen-es
  test/unit/          Vitest tests
  test/e2e/           Playwright tests against the real server
```

## Tests

```bash
go test -race ./template/...   # rules, plus a full game over real WebSockets

cd template/client
npm run lint                   # ESLint with eslint-plugin-jsdoc
npm test                       # Vitest unit tests
npx playwright install chromium   # once
npm run test:e2e               # builds the client and server, then two browsers play
```

`npm run test:e2e` starts the server on port 18080 with an 8-second turn
limit (`test/e2e/settings.js`), and stops it afterwards.

## Regenerate the protobuf code

After changing `proto/game.proto`, run `npm run proto` in `template/client`
(it runs buf through `go run`, with `protoc-gen-es` from the dev
dependencies), and regenerate the Go code as the root README says. A Go test
(`client/descriptor_test.go`) compares the schema embedded in
`src/gen/game_pb.js` with `pkg/pb`, so `go test ./...` fails until both are
regenerated.
