import { describe, expect, it } from 'vitest';
import {
  CHAT_LIMIT,
  boardText,
  canPlace,
  cellAt,
  initialState,
  isMyTurn,
  myMark,
  reduce,
  resultText,
  secondsLeft,
  statusText,
  timerText,
} from '../../src/game-state.js';
import { CANCEL_QUEUE_FIELD, EndCause, QUEUE_FIELD } from '../../src/protocol.js';

const json = (o) => new TextEncoder().encode(JSON.stringify(o));
const me = { id: '1', name: 'player-1', elo: 1000 };
const bob = { id: '2', name: 'bob', elo: 1000 };

/**
 * Applies events in order.
 * @param {...{ case: string, value?: object }} events Events.
 * @returns {import('../../src/game-state.js').State} Final state.
 */
const run = (...events) => events.reduce((s, e) => reduce(s, e), initialState());

const welcome = { case: 'welcome', value: { player: me } };
const lobby = { case: 'lobbyState', value: { roomId: 'default', players: [{ ...me, name: 'alice' }] } };
const match = (first = me, second = bob) => ({ case: 'matchFound', value: { sessionId: 's', players: [first, second] } });
const state = (board, turn, n, winLine, turnTimeLeftMs = 0) => ({
  case: 'gameState',
  value: { sessionId: 's', state: json({ board, players: ['1', '2'], winLine }), currentTurn: turn, turnNumber: n, turnTimeLeftMs },
});
const over = (winnerId, reason, cause = EndCause.RESULT) => ({ case: 'gameOver', value: { winnerId, reason, cause, scores: {} } });
const empty = Array(9).fill(0);

describe('flow', () => {
  it('goes connecting -> name -> lobby -> queued -> playing', () => {
    let s = initialState();
    expect(s.phase).toBe('connecting');
    s = reduce(s, { case: 'open' });
    expect(statusText(s)).toBe('Connecting…');
    s = reduce(s, welcome);
    expect(s.phase).toBe('name');
    expect(s.me).toEqual(me);
    s = reduce(s, lobby);
    expect(s.phase).toBe('lobby');
    expect(s.me.name).toBe('alice');
    s = reduce(s, { case: 'queued' });
    expect(s.phase).toBe('queued');
    expect(statusText(s)).toMatch(/Searching/);
    s = reduce(s, match());
    expect(s.phase).toBe('playing');
    expect(s.opponent).toEqual(bob);
    expect(myMark(s)).toBe('X');
    expect(isMyTurn(s)).toBe(true);
  });

  it('cancel returns to the lobby only while queued', () => {
    let s = run(welcome, lobby, { case: 'queued' }, { case: 'cancelled' });
    expect(s.phase).toBe('lobby');
    s = run(welcome, lobby, { case: 'queued' }, match(), { case: 'cancelled' });
    expect(s.phase).toBe('playing');
  });

  it('a refused queue request leaves the search and shows the error', () => {
    const s = run(welcome, lobby, { case: 'queued' }, { case: 'error', value: { code: 409, message: 'already in a game session' } });
    expect(s.phase).toBe('lobby');
    expect(s.error).toBe('already in a game session');
  });

  it('another error while queued keeps the search going', () => {
    const s = run(welcome, lobby, { case: 'queued' }, { case: 'error', value: { code: 400, message: 'chat must be 1-500 characters' } });
    expect(s.phase).toBe('queued');
    expect(s.error).toBe('chat must be 1-500 characters');
  });

  it('a game that failed to start ends the search', () => {
    const s = run(welcome, lobby, { case: 'queued' }, { case: 'error', value: { code: 500, message: 'the game failed to start' } });
    expect(s.phase).toBe('lobby');
    expect(s.error).toBe('the game failed to start');
  });

  it('a rate-limited message keeps the search going', () => {
    const s = run(welcome, lobby, { case: 'queued' }, { case: 'error', value: { code: 429, message: 'too many chat messages; slow down', requestField: 3 } });
    expect(s.phase).toBe('queued');
  });

  it('a dropped queue request ends the search', () => {
    const dropped = { case: 'error', value: { code: 429, message: 'too many messages; slow down', requestField: QUEUE_FIELD } };
    const s = run(welcome, lobby, { case: 'queued' }, dropped);
    expect(QUEUE_FIELD).toBe(4);
    expect(s.phase).toBe('lobby');
    expect(s.error).toBe('too many messages; slow down');
  });

  it('a dropped cancel puts the player back in the queue', () => {
    const dropped = { case: 'error', value: { code: 429, message: 'too many messages; slow down', requestField: CANCEL_QUEUE_FIELD } };
    const s = run(welcome, lobby, { case: 'queued' }, { case: 'cancelled' }, dropped);
    expect(CANCEL_QUEUE_FIELD).toBe(5);
    expect(s.phase).toBe('queued');
    expect(s.error).toBe('too many messages; slow down');
  });

  it('a chat refused outside a room keeps the search going', () => {
    const s = run(welcome, { case: 'queued' }, { case: 'error', value: { code: 404, message: 'not in a lobby room' } });
    expect(s.phase).toBe('queued');
  });

  it('blocks a second move until the answer arrives', () => {
    let s = run(welcome, lobby, match(), state(empty, '1', 1));
    expect(canPlace(s, 0)).toBe(true);
    s = reduce(s, { case: 'placed' });
    expect(canPlace(s, 1)).toBe(false);
    const after = reduce(s, state([1, 0, 0, 0, 0, 0, 0, 0, 0], '2', 2));
    expect(after.pending).toBe(false);
    // A rejected move gets no GameState; the error unblocks the board.
    s = reduce(s, { case: 'error', value: { code: 400, message: 'cell is already taken' } });
    expect(canPlace(s, 1)).toBe(true);
  });

  it('an error mid-game keeps the game and clears on the next state', () => {
    let s = run(welcome, lobby, match(), { case: 'error', value: { code: 400, message: 'cell is already taken' } });
    expect(s.phase).toBe('playing');
    expect(s.error).toBe('cell is already taken');
    s = reduce(s, state(empty, '1', 1));
    expect(s.error).toBe('');
  });

  it('marks this player O when second', () => {
    const s = run(welcome, lobby, match(bob, me));
    expect(myMark(s)).toBe('O');
    expect(isMyTurn(s)).toBe(false);
    expect(statusText(s)).toBe("bob's turn");
  });

  it('close disconnects from any phase', () => {
    const s = run(welcome, lobby, match(), { case: 'close' });
    expect(s.phase).toBe('disconnected');
    expect(statusText(s)).toMatch(/Disconnected/);
  });
});

describe('game', () => {
  it('applies GameState and enforces cell rules client-side', () => {
    const board = [1, 0, 0, 0, 2, 0, 0, 0, 0];
    const s = run(welcome, lobby, match(), state(board, '1', 3));
    expect(s.board).toEqual(board);
    expect(s.turnNumber).toBe(3);
    expect(boardText(s.board)).toBe('X...O....');
    expect(canPlace(s, 1)).toBe(true);
    expect(canPlace(s, 0)).toBe(false); // taken
    expect(canPlace(s, 9)).toBe(false); // off the board
    expect(canPlace(s, -1)).toBe(false);
    expect(canPlace(reduce(s, state(board, '2', 3)), 1)).toBe(false); // not my turn
  });

  it('reports a win with the new rating', () => {
    const s = run(
      welcome,
      lobby,
      match(),
      state([1, 1, 1, 2, 2, 0, 0, 0, 0], '', 6, [0, 1, 2]),
      { case: 'gameOver', value: { winnerId: '1', reason: 'three in a row', scores: { 1: 1016, 2: 984 } } },
    );
    expect(s.phase).toBe('over');
    expect(s.winLine).toEqual([0, 1, 2]);
    expect(s.result).toEqual({ outcome: 'win', reason: 'three in a row', rating: 1016 });
    expect(s.me.elo).toBe(1016);
    expect(statusText(s)).toBe('You win!');
    expect(canPlace(s, 8)).toBe(false);
  });

  it('blocks moves between the deciding GameState and GameOver', () => {
    const won = [1, 1, 1, 2, 2, 0, 0, 0, 0];
    // The server names nobody to move once the game has a result.
    const s = run(welcome, lobby, match(bob, me), state(won, '', 6, [0, 1, 2]));
    expect(s.phase).toBe('playing');
    expect(isMyTurn(s)).toBe(false);
    expect(canPlace(s, 8)).toBe(false);
    expect(statusText(s)).toBe('Game over.');
    // Even a turn id with a win or a full board on screen allows no move.
    expect(canPlace(run(welcome, lobby, match(bob, me), state(won, '1', 6, [0, 1, 2])), 8)).toBe(false);
    const full = [1, 2, 1, 1, 2, 2, 2, 1, 1];
    expect(isMyTurn(run(welcome, lobby, match(), state(full, '1', 10)))).toBe(false);
  });

  it('GameOver clears an error left from the last move', () => {
    const s = run(
      welcome,
      lobby,
      match(),
      { case: 'error', value: { code: 403, message: 'game is over' } },
      { case: 'gameOver', value: { winnerId: '2', reason: 'three in a row', scores: {} } },
    );
    expect(s.error).toBe('');
    expect(s.currentTurn).toBe('');
  });

  it('reports a loss and a draw', () => {
    const lost = run(welcome, lobby, match(), { case: 'gameOver', value: { winnerId: '2', reason: 'three in a row', scores: {} } });
    expect(resultText(lost)).toBe('You lose.');
    expect(lost.me.elo).toBe(1000);
    const draw = run(welcome, lobby, match(), { case: 'gameOver', value: { winnerId: '', reason: 'board full', scores: { 1: 1000 } } });
    expect(resultText(draw)).toBe("It's a draw!");
  });

  it('explains an opponent disconnect', () => {
    const s = run(welcome, lobby, match(), {
      case: 'gameOver',
      value: { winnerId: '1', reason: 'opponent disconnected', cause: EndCause.FORFEIT, scores: { 1: 1016 } },
    });
    expect(statusText(s)).toBe('Opponent disconnected. You win!');
  });

  it('explains a resignation, a timeout and a server error', () => {
    expect(statusText(run(welcome, lobby, match(), over('1', 'player resigned', EndCause.RESIGN)))).toBe('Opponent resigned. You win!');
    expect(statusText(run(welcome, lobby, match(), over('2', 'player resigned', EndCause.RESIGN)))).toBe('You resigned.');
    expect(statusText(run(welcome, lobby, match(), over('1', 'turn timed out', EndCause.TIMEOUT)))).toBe('Opponent ran out of time. You win!');
    expect(statusText(run(welcome, lobby, match(), over('2', 'turn timed out', EndCause.TIMEOUT)))).toBe('You ran out of time.');
    expect(statusText(run(welcome, lobby, match(), over('', 'game error', EndCause.GAME_ERROR)))).toBe('Game ended: the server hit an error.');
  });

  it('explains a game result by its cause, not by reason text that matches a session reason', () => {
    expect(statusText(run(welcome, lobby, match(), over('1', 'game error')))).toBe('You win!');
    expect(statusText(run(welcome, lobby, match(), over('2', 'player resigned')))).toBe('You lose.');
    expect(statusText(run(welcome, lobby, match(), over('', 'turn timed out')))).toBe("It's a draw!");
  });

  it('counts down the turn clock from GameState', () => {
    const t0 = 1_000_000;
    let s = reduce(run(welcome, lobby, match()), state(empty, '1', 1, undefined, 60_000), t0);
    expect(s.turnDeadline).toBe(t0 + 60_000);
    expect(secondsLeft(s, t0)).toBe(60);
    expect(timerText(s, t0 + 15_500)).toBe('Your time: 45s');
    expect(timerText(s, t0 + 90_000)).toBe('Your time: 0s');
    s = reduce(s, state([1, 0, 0, 0, 0, 0, 0, 0, 0], '2', 2, undefined, 60_000), t0 + 2_000);
    expect(timerText(s, t0 + 3_000)).toBe("bob's time: 59s");
    // No clock without a limit, and none once the game is over.
    expect(timerText(reduce(s, state(empty, '2', 2), t0))).toBe('');
    expect(timerText(reduce(s, over('1', 'three in a row')))).toBe('');
  });

  it('play again clears the previous board and opponent while searching', () => {
    const s = run(
      welcome,
      lobby,
      match(),
      state([1, 1, 1, 2, 2, 0, 0, 0, 0], '', 6, [0, 1, 2]),
      over('1', 'three in a row'),
      { case: 'queued' },
    );
    expect(s.phase).toBe('queued');
    expect(s.board).toEqual(empty);
    expect(s.opponent).toBeNull();
    expect(s.players).toEqual([]);
    expect(myMark(s)).toBe('');
    expect(s.winLine).toBeNull();
    expect(s.result).toBeNull();
  });

  it('play again starts a fresh board', () => {
    const s = run(
      welcome,
      lobby,
      match(),
      state([1, 1, 1, 2, 2, 0, 0, 0, 0], '', 6, [0, 1, 2]),
      { case: 'gameOver', value: { winnerId: '1', reason: 'three in a row', scores: {} } },
      { case: 'queued' },
      match(bob, me),
    );
    expect(s.phase).toBe('playing');
    expect(s.board).toEqual(empty);
    expect(s.winLine).toBeNull();
    expect(s.result).toBeNull();
    expect(myMark(s)).toBe('O');
  });
});

describe('lobby and chat', () => {
  it('tracks joins and leaves', () => {
    let s = run(welcome, lobby, { case: 'playerJoined', value: { player: bob } });
    expect(s.lobby.map((p) => p.name)).toEqual(['alice', 'bob']);
    s = reduce(s, { case: 'playerJoined', value: { player: { ...bob, name: 'bobby' } } });
    expect(s.lobby).toHaveLength(2);
    s = reduce(s, { case: 'playerLeft', value: { playerId: '2' } });
    expect(s.lobby.map((p) => p.id)).toEqual(['1']);
  });

  it('refreshes a rating in place and for this player', () => {
    let s = run(welcome, lobby, { case: 'playerJoined', value: { player: bob } });
    s = reduce(s, { case: 'playerUpdated', value: { player: { ...me, name: 'alice', elo: 1016 } } });
    s = reduce(s, { case: 'playerUpdated', value: { player: { ...bob, elo: 984 } } });
    expect(s.lobby).toEqual([
      { id: '1', name: 'alice', elo: 1016 },
      { id: '2', name: 'bob', elo: 984 },
    ]);
    expect(s.me).toEqual({ id: '1', name: 'alice', elo: 1016 });
    s = reduce(s, { case: 'playerUpdated', value: { player: { id: '9', name: 'gone', elo: 1 } } });
    expect(s.lobby).toHaveLength(2);
  });

  it('keeps the last chat lines and marks mine', () => {
    let s = run(welcome, lobby);
    for (let i = 0; i < CHAT_LIMIT + 5; i++) {
      s = reduce(s, { case: 'chatBroadcast', value: { playerId: i % 2 ? '1' : '2', playerName: 'x', text: `m${i}` } });
    }
    expect(s.chat).toHaveLength(CHAT_LIMIT);
    expect(s.chat.at(-1)).toEqual({ name: 'x', text: `m${CHAT_LIMIT + 4}`, mine: false });
    expect(s.chat.at(-2).mine).toBe(true);
  });

  it('ignores unknown events', () => {
    const s = run(welcome);
    expect(reduce(s, { case: undefined })).toBe(s);
  });
});

describe('cellAt', () => {
  it('maps points to cells row by row', () => {
    expect(cellAt(0, 0, 300)).toBe(0);
    expect(cellAt(150, 150, 300)).toBe(4);
    expect(cellAt(299, 0, 300)).toBe(2);
    expect(cellAt(0, 299, 300)).toBe(6);
    expect(cellAt(299.9, 299.9, 300)).toBe(8);
  });

  it('returns -1 outside the board', () => {
    expect(cellAt(-1, 0, 300)).toBe(-1);
    expect(cellAt(300, 0, 300)).toBe(-1);
    expect(cellAt(0, 300, 300)).toBe(-1);
    expect(cellAt(NaN, 0, 300)).toBe(-1);
  });
});
