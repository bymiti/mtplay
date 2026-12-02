import { create, fromBinary, toBinary } from '@bufbuild/protobuf';
import { describe, expect, it } from 'vitest';
import { EnvelopeSchema } from '../../src/gen/game_pb.js';
import * as protocol from '../../src/protocol.js';

/**
 * Decodes bytes the client would send, as the server does.
 * @param {Uint8Array} bytes Encoded Envelope.
 * @returns {{ case: string | undefined, value?: object }} Payload.
 */
const asServer = (bytes) => fromBinary(EnvelopeSchema, bytes).payload;

/**
 * Encodes a server message, as the server does.
 * @param {{ case: string, value: object }} payload Payload.
 * @returns {Uint8Array} Encoded Envelope.
 */
const fromServer = (payload) => toBinary(EnvelopeSchema, create(EnvelopeSchema, { payload }));

describe('client messages', () => {
  it('joinLobby carries the name', () => {
    const p = asServer(protocol.joinLobby('alice'));
    expect(p.case).toBe('joinLobby');
    expect(p.value.playerName).toBe('alice');
    expect(p.value.roomId).toBe('');
  });

  it('queue, cancelQueue and resign are empty requests', () => {
    expect(asServer(protocol.queue()).case).toBe('queue');
    expect(asServer(protocol.cancelQueue()).case).toBe('cancelQueue');
    expect(asServer(protocol.resign()).case).toBe('resign');
  });

  it('chat carries the text', () => {
    const p = asServer(protocol.chat('hi'));
    expect(p).toMatchObject({ case: 'chat', value: { text: 'hi' } });
  });

  it('place sends one byte with the cell', () => {
    for (const cell of [0, 4, 8]) {
      const p = asServer(protocol.place(cell));
      expect(p.case).toBe('gameAction');
      expect(p.value.actionType).toBe(protocol.ACTION_PLACE);
      expect([...p.value.data]).toEqual([cell]);
    }
  });
});

describe('decode', () => {
  it('reads Uint8Array and ArrayBuffer frames', () => {
    const bytes = fromServer({ case: 'welcome', value: { player: { id: '7', name: 'player-7', elo: 1000 } } });
    for (const frame of [bytes, bytes.slice().buffer]) {
      const p = protocol.decode(frame);
      expect(p.case).toBe('welcome');
      expect(p.value.player).toMatchObject({ id: '7', name: 'player-7', elo: 1000 });
    }
  });

  it('reads the turn time left from GameState', () => {
    const p = protocol.decode(fromServer({ case: 'gameState', value: { currentTurn: '1', turnNumber: 1, turnTimeLeftMs: 60000 } }));
    expect(p.value.turnTimeLeftMs).toBe(60000);
  });

  it('reads GameOver scores as a map', () => {
    const p = protocol.decode(
      fromServer({ case: 'gameOver', value: { winnerId: '1', reason: 'three in a row', scores: { 1: 1016, 2: 984 } } }),
    );
    expect(p.value.scores).toEqual({ 1: 1016, 2: 984 });
  });

  it('throws on garbage', () => {
    expect(() => protocol.decode(Uint8Array.of(0xff, 0xff, 0xff))).toThrow();
  });
});

describe('parseBoardState', () => {
  const enc = (o) => new TextEncoder().encode(JSON.stringify(o));

  it('reads the board, players and win line', () => {
    const st = protocol.parseBoardState(enc({ board: [1, 1, 1, 2, 2, 0, 0, 0, 0], players: ['a', 'b'], winLine: [0, 1, 2] }));
    expect(st).toEqual({ board: [1, 1, 1, 2, 2, 0, 0, 0, 0], players: ['a', 'b'], winLine: [0, 1, 2] });
  });

  it('defaults missing fields', () => {
    expect(protocol.parseBoardState(enc({}))).toEqual({ board: Array(9).fill(0), players: [], winLine: null });
  });
});
