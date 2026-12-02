// Client state as a pure reducer: server messages and local events go in,
// a new state comes out. Nothing here touches the DOM, Phaser or the
// network, so it is unit-tested on its own.
import { CANCEL_QUEUE_FIELD, EndCause, QUEUE_FIELD, parseBoardState } from './protocol.js';

/** Most chat lines kept in memory. */
export const CHAT_LIMIT = 50;

/**
 * Error codes that end a search: a refused queue request (409), and a game
 * that failed to start (500). A dropped queue request (429 naming
 * QUEUE_FIELD) ends it too.
 */
const ENDS_SEARCH = [409, 500];

/** Marks by board value: 1 is X, 2 is O. */
export const MARKS = ['', 'X', 'O'];

/**
 * @typedef {{ id: string, name: string, elo: number }} PlayerInfo
 */

/**
 * @typedef {object} Result
 * @property {'win' | 'loss' | 'draw'} outcome From this player's view.
 * @property {string} reason Server reason, such as "three in a row".
 * @property {number} cause What ended the game, an EndCause value.
 * @property {number | undefined} rating This player's rating after the game.
 */

/**
 * @typedef {object} State
 * @property {'connecting' | 'name' | 'lobby' | 'queued' | 'playing' | 'over' | 'disconnected'} phase
 *   Where the player is in the flow.
 * @property {PlayerInfo | null} me This player, from Welcome.
 * @property {PlayerInfo | null} opponent The opponent in the current game.
 * @property {PlayerInfo[]} lobby Players in the lobby room.
 * @property {{ name: string, text: string, mine: boolean }[]} chat Recent chat lines.
 * @property {number[]} board Nine cells: 0 empty, 1 X, 2 O.
 * @property {string[]} players Player ids for X and O, in turn order.
 * @property {number[] | null} winLine The winning cells, once someone won.
 * @property {string} currentTurn Id of the player to move; '' once the game
 *   has a result.
 * @property {number} turnNumber Turn counter, starting at 1.
 * @property {number} turnDeadline Local time (ms since the epoch) when the
 *   player to move runs out of time; 0 when turns have no limit.
 * @property {Result | null} result The finished game's result.
 * @property {boolean} pending A move was sent and its answer has not arrived.
 * @property {string} error Last error message, cleared by the next good event.
 */

/**
 * The state before the connection opens.
 * @returns {State} Initial state.
 */
export function initialState() {
  return {
    phase: 'connecting',
    me: null,
    opponent: null,
    lobby: [],
    chat: [],
    board: Array(9).fill(0),
    players: [],
    winLine: null,
    currentTurn: '',
    turnNumber: 0,
    turnDeadline: 0,
    result: null,
    pending: false,
    error: '',
  };
}

/**
 * The game fields of a state with no game: an empty board, no opponent, no
 * result.
 * @returns {Partial<State>} Fields to spread over a state.
 */
function noGame() {
  return {
    opponent: null,
    players: [],
    board: Array(9).fill(0),
    winLine: null,
    currentTurn: '',
    turnNumber: 0,
    turnDeadline: 0,
    result: null,
    pending: false,
  };
}

/**
 * Converts a protobuf PlayerInfo to a plain object.
 * @param {{ id: string, name: string, elo: number } | undefined} p Message.
 * @returns {PlayerInfo} Player.
 */
function info(p) {
  return { id: p?.id ?? '', name: p?.name ?? '', elo: p?.elo ?? 0 };
}

/**
 * Applies one event. Server events are decoded Envelope payloads; local
 * events use the cases 'open', 'close', 'queued', 'cancelled' and 'placed'
 * (a move was sent).
 * @param {State} state Current state.
 * @param {{ case: string | undefined, value?: object }} event Event to apply.
 * @param {number} [now] Local time of the event, in ms since the epoch.
 * @returns {State} Next state.
 */
export function reduce(state, event, now = Date.now()) {
  const v = event.value;
  switch (event.case) {
    case 'open':
      return { ...state, phase: 'connecting', error: '' };
    case 'close':
      return { ...state, phase: 'disconnected', error: 'Disconnected from the server.' };
    case 'welcome':
      return { ...state, phase: 'name', me: info(v.player), error: '' };
    case 'lobbyState': {
      const lobby = v.players.map(info);
      const self = lobby.find((p) => p.id === state.me?.id);
      return {
        ...state,
        phase: state.phase === 'name' ? 'lobby' : state.phase,
        me: self ? { ...state.me, name: self.name } : state.me,
        lobby,
        error: '',
      };
    }
    case 'playerJoined': {
      const p = info(v.player);
      return { ...state, lobby: [...state.lobby.filter((x) => x.id !== p.id), p] };
    }
    case 'playerUpdated': {
      const p = info(v.player);
      return {
        ...state,
        lobby: state.lobby.map((x) => (x.id === p.id ? p : x)),
        me: state.me?.id === p.id ? p : state.me,
      };
    }
    case 'playerLeft':
      return { ...state, lobby: state.lobby.filter((x) => x.id !== v.playerId) };
    case 'chatBroadcast': {
      const line = { name: v.playerName, text: v.text, mine: v.playerId === state.me?.id };
      return { ...state, chat: [...state.chat, line].slice(-CHAT_LIMIT) };
    }
    case 'queued':
      // The previous game, if any, is cleared while searching.
      return { ...state, ...noGame(), phase: 'queued', error: '' };
    case 'cancelled':
      return state.phase === 'queued' ? { ...state, phase: 'lobby' } : state;
    case 'matchFound': {
      const players = v.players.map(info);
      return {
        ...state,
        ...noGame(),
        phase: 'playing',
        opponent: players.find((p) => p.id !== state.me?.id) ?? null,
        players: players.map((p) => p.id),
        currentTurn: players[0]?.id ?? '',
        turnNumber: 1,
        error: '',
      };
    }
    case 'gameState': {
      const b = parseBoardState(v.state);
      return {
        ...state,
        board: b.board,
        players: b.players.length ? b.players : state.players,
        winLine: b.winLine,
        currentTurn: v.currentTurn,
        turnNumber: v.turnNumber,
        turnDeadline: v.turnTimeLeftMs > 0 ? now + v.turnTimeLeftMs : 0,
        pending: false,
        error: '',
      };
    }
    case 'gameOver': {
      const myId = state.me?.id;
      let outcome = 'draw';
      if (v.winnerId) outcome = v.winnerId === myId ? 'win' : 'loss';
      const rating = v.scores?.[myId];
      return {
        ...state,
        phase: 'over',
        result: { outcome, reason: v.reason, cause: v.cause, rating },
        currentTurn: '',
        turnDeadline: 0,
        pending: false,
        error: '',
        me: state.me && rating !== undefined ? { ...state.me, elo: rating } : state.me,
      };
    }
    case 'placed':
      return { ...state, pending: true };
    case 'error': {
      // A refused queue request (409), a game that failed to start (500)
      // and a queue request the server dropped over its rate limit (429
      // with requestField naming queue) end the search. Other refusals,
      // such as chat outside a room (404) or another dropped message (429),
      // leave the player queued. A rejected move gets no GameState, so the
      // error also unblocks the board.
      const endsSearch = ENDS_SEARCH.includes(v.code) || v.requestField === QUEUE_FIELD;
      // A dropped cancel (429 naming cancel_queue) means the server still has
      // the player queued, so the local 'cancelled' is undone.
      if (v.code === 429 && v.requestField === CANCEL_QUEUE_FIELD && state.phase === 'lobby') {
        return { ...state, phase: 'queued', pending: false, error: v.message };
      }
      return {
        ...state,
        phase: state.phase === 'queued' && endsSearch ? 'lobby' : state.phase,
        pending: false,
        error: v.message,
      };
    }
    default:
      return state;
  }
}

/**
 * This player's mark in the current game.
 * @param {State} state Current state.
 * @returns {'X' | 'O' | ''} Mark, or '' when not in a game.
 */
export function myMark(state) {
  const i = state.players.indexOf(state.me?.id ?? '');
  return i < 0 ? '' : /** @type {'X' | 'O'} */ (MARKS[i + 1]);
}

/**
 * Whether this player may move now.
 * @param {State} state Current state.
 * @returns {boolean} True on this player's turn in a running game, never
 *   once the board shows a win or is full.
 */
export function isMyTurn(state) {
  const decided = state.winLine !== null || state.board.every((c) => c !== 0);
  return state.phase === 'playing' && state.me !== null && !decided && state.currentTurn === state.me.id;
}

/**
 * Whether a click on cell should send a move.
 * @param {State} state Current state.
 * @param {number} cell Cell index.
 * @returns {boolean} True when it is this player's turn, no move is waiting
 *   for an answer and the cell is empty.
 */
export function canPlace(state, cell) {
  return isMyTurn(state) && !state.pending && Number.isInteger(cell) && cell >= 0 && cell < 9 && state.board[cell] === 0;
}

/**
 * One-line status for the current state.
 * @param {State} state Current state.
 * @returns {string} Status text.
 */
export function statusText(state) {
  const opponent = state.opponent?.name || 'Opponent';
  switch (state.phase) {
    case 'connecting':
      return 'Connecting…';
    case 'name':
      return 'Enter your name to join the lobby.';
    case 'lobby':
      return 'Ready. Find a match to play.';
    case 'queued':
      return 'Searching for an opponent…';
    case 'playing':
      if (!state.currentTurn) return 'Game over.';
      return isMyTurn(state) ? `Your turn (${myMark(state)})` : `${opponent}'s turn`;
    case 'over':
      return resultText(state);
    case 'disconnected':
      return 'Disconnected. Reload the page to reconnect.';
    default:
      return '';
  }
}

/**
 * Describes a finished game.
 * @param {State} state Current state.
 * @returns {string} Result text, or '' while no game has finished.
 */
export function resultText(state) {
  const r = state.result;
  if (!r) return '';
  switch (r.cause) {
    case EndCause.FORFEIT:
      return r.outcome === 'win' ? 'Opponent disconnected. You win!' : 'Game ended: a player disconnected.';
    case EndCause.RESIGN:
      return r.outcome === 'win' ? 'Opponent resigned. You win!' : 'You resigned.';
    case EndCause.TIMEOUT:
      return r.outcome === 'win' ? 'Opponent ran out of time. You win!' : 'You ran out of time.';
    case EndCause.GAME_ERROR:
      return 'Game ended: the server hit an error.';
  }
  if (r.outcome === 'draw') return "It's a draw!";
  return r.outcome === 'win' ? 'You win!' : 'You lose.';
}

/**
 * Whole seconds the player to move has left, rounded up.
 * @param {State} state Current state.
 * @param {number} [now] Local time, in ms since the epoch.
 * @returns {number | null} Seconds left, or null when no clock runs.
 */
export function secondsLeft(state, now = Date.now()) {
  if (state.phase !== 'playing' || !state.currentTurn || !state.turnDeadline) return null;
  return Math.max(0, Math.ceil((state.turnDeadline - now) / 1000));
}

/**
 * The turn clock as text, such as "Your time: 42s" or "bob's time: 7s".
 * @param {State} state Current state.
 * @param {number} [now] Local time, in ms since the epoch.
 * @returns {string} Clock text, or '' when no clock runs.
 */
export function timerText(state, now = Date.now()) {
  const left = secondsLeft(state, now);
  if (left === null) return '';
  const who = state.currentTurn === state.me?.id ? 'Your' : `${state.opponent?.name || 'Opponent'}'s`;
  return `${who} time: ${left}s`;
}

/**
 * Board as text, one character per cell ('X', 'O' or '.'), row by row.
 * @param {number[]} board Nine cells.
 * @returns {string} For example "XO.X.O...".
 */
export function boardText(board) {
  return board.map((c) => MARKS[c] || '.').join('');
}

/**
 * Maps a point on the square board to a cell.
 * @param {number} x Horizontal offset from the board's left edge.
 * @param {number} y Vertical offset from the board's top edge.
 * @param {number} size Board width and height.
 * @returns {number} Cell index 0-8, or -1 outside the board.
 */
export function cellAt(x, y, size) {
  if (!(x >= 0 && y >= 0 && x < size && y < size)) return -1;
  const cell = size / 3;
  return Math.floor(y / cell) * 3 + Math.floor(x / cell);
}
