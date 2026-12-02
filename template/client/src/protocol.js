// Encodes client messages and decodes server messages. Every message is a
// binary protobuf Envelope (see proto/game.proto); this module is the only
// place that knows the wire format.
import { create, fromBinary, toBinary } from '@bufbuild/protobuf';
import { EndCause, EnvelopeSchema } from './gen/game_pb.js';

export { EndCause };

/** Action type of a move, matching tictactoe.ActionPlace on the server. */
export const ACTION_PLACE = 'place';

/**
 * Envelope field number of QueueRequest. An Error whose requestField equals
 * it answers a queue request the server dropped.
 */
export const QUEUE_FIELD = EnvelopeSchema.field.queue.number;

/**
 * Envelope field number of CancelQueueRequest. An Error whose requestField
 * equals it answers a cancel the server dropped, so the player is still queued.
 */
export const CANCEL_QUEUE_FIELD = EnvelopeSchema.field.cancelQueue.number;

/**
 * A decoded Envelope payload, such as `{ case: 'gameState', value: {...} }`.
 * @typedef {{ case: string | undefined, value?: object }} Payload
 */

/**
 * Encodes one Envelope payload.
 * @param {Payload} payload Envelope oneof case and its message fields.
 * @returns {Uint8Array} Binary protobuf.
 */
export function encode(payload) {
  return toBinary(EnvelopeSchema, create(EnvelopeSchema, { payload }));
}

/**
 * Joins the lobby, which also sets the player's display name.
 * @param {string} name Display name.
 * @returns {Uint8Array} Encoded message.
 */
export function joinLobby(name) {
  return encode({ case: 'joinLobby', value: { playerName: name } });
}

/**
 * Enters matchmaking.
 * @returns {Uint8Array} Encoded message.
 */
export function queue() {
  return encode({ case: 'queue', value: {} });
}

/**
 * Leaves matchmaking.
 * @returns {Uint8Array} Encoded message.
 */
export function cancelQueue() {
  return encode({ case: 'cancelQueue', value: {} });
}

/**
 * Sends a chat line to the lobby room.
 * @param {string} text Chat text.
 * @returns {Uint8Array} Encoded message.
 */
export function chat(text) {
  return encode({ case: 'chat', value: { text } });
}

/**
 * Places the player's mark on a cell.
 * @param {number} cell Cell index 0-8, row by row.
 * @returns {Uint8Array} Encoded message.
 */
export function place(cell) {
  return encode({
    case: 'gameAction',
    value: { actionType: ACTION_PLACE, data: Uint8Array.of(cell) },
  });
}

/**
 * Resigns the current game; the opponent wins.
 * @returns {Uint8Array} Encoded message.
 */
export function resign() {
  return encode({ case: 'resign', value: {} });
}

/**
 * Decodes a server message.
 * @param {ArrayBuffer | Uint8Array} data Binary frame from the WebSocket.
 * @returns {Payload} The Envelope payload.
 */
export function decode(data) {
  const bytes = data instanceof Uint8Array ? data : new Uint8Array(data);
  return fromBinary(EnvelopeSchema, bytes).payload;
}

/**
 * Board state sent in GameState.state.
 * @typedef {object} BoardState
 * @property {number[]} board Nine cells: 0 empty, 1 X, 2 O.
 * @property {string[]} players Player ids for X and O.
 * @property {number[] | null} winLine The winning cells, once someone won.
 */

/**
 * Parses the JSON board state the server sends in GameState.state.
 * @param {Uint8Array} bytes UTF-8 JSON.
 * @returns {BoardState} The board.
 */
export function parseBoardState(bytes) {
  const raw = JSON.parse(new TextDecoder().decode(bytes));
  return {
    board: Array.isArray(raw.board) ? raw.board.slice(0, 9) : Array(9).fill(0),
    players: Array.isArray(raw.players) ? raw.players : [],
    winLine: Array.isArray(raw.winLine) ? raw.winLine : null,
  };
}
