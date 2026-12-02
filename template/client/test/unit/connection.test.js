import { create, toBinary } from '@bufbuild/protobuf';
import { describe, expect, it } from 'vitest';
import { connect, wsUrl } from '../../src/connection.js';
import { EnvelopeSchema } from '../../src/gen/game_pb.js';

/** A WebSocket stand-in that records sends and lets tests fire events. */
class FakeSocket extends EventTarget {
  static OPEN = 1;

  /** @param {string} url URL. */
  constructor(url) {
    super();
    this.url = url;
    this.readyState = 0;
    /** @type {Uint8Array[]} */
    this.sent = [];
    FakeSocket.last = this;
  }

  /** @param {Uint8Array} data Frame. */
  send(data) {
    this.sent.push(data);
  }

  /** Fires close. */
  close() {
    this.dispatchEvent(new Event('close'));
  }

  /**
   * Fires a message event.
   * @param {ArrayBuffer} data Frame.
   */
  receive(data) {
    const e = new Event('message');
    e.data = data;
    this.dispatchEvent(e);
  }
}

describe('wsUrl', () => {
  it('follows the page scheme and host', () => {
    expect(wsUrl({ protocol: 'http:', host: 'localhost:18080' })).toBe('ws://localhost:18080/ws');
    expect(wsUrl({ protocol: 'https:', host: 'game.example.com' })).toBe('wss://game.example.com/ws');
  });
});

describe('connect', () => {
  it('reports open, decoded messages and close, and sends only when open', () => {
    const events = [];
    const conn = connect('ws://x/ws', (e) => events.push(e), /** @type {typeof WebSocket} */ (/** @type {unknown} */ (FakeSocket)));
    const sock = FakeSocket.last;
    expect(sock.binaryType).toBe('arraybuffer');

    conn.send(Uint8Array.of(1));
    expect(sock.sent).toHaveLength(0);

    sock.readyState = FakeSocket.OPEN;
    sock.dispatchEvent(new Event('open'));
    conn.send(Uint8Array.of(1));
    expect(sock.sent).toHaveLength(1);

    const frame = toBinary(EnvelopeSchema, create(EnvelopeSchema, { payload: { case: 'error', value: { code: 403, message: 'not your turn' } } }));
    sock.receive(frame.slice().buffer);
    sock.receive(Uint8Array.of(0xff, 0xff).buffer); // dropped, not thrown
    conn.close();

    expect(events.map((e) => e.case)).toEqual(['open', 'error', 'close']);
    expect(events[1].value.message).toBe('not your turn');
  });
});
