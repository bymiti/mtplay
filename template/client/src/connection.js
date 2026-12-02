// A thin WebSocket wrapper: binary frames in and out, decoded with the
// protocol module.
import { decode } from './protocol.js';

/**
 * The WebSocket URL for the server that served this page.
 * @param {{ protocol: string, host: string }} location Page location.
 * @returns {string} For example "wss://game.example.com/ws".
 */
export function wsUrl(location) {
  const scheme = location.protocol === 'https:' ? 'wss:' : 'ws:';
  return `${scheme}//${location.host}/ws`;
}

/**
 * Opens a connection and reports every event to onEvent: `{ case: 'open' }`,
 * each decoded server payload, then `{ case: 'close' }`.
 * @param {string} url WebSocket URL.
 * @param {(event: { case: string | undefined, value?: object }) => void} onEvent Event callback.
 * @param {typeof WebSocket} [Socket] WebSocket class, replaceable in tests.
 * @returns {{ send: (bytes: Uint8Array) => void, close: () => void }} Connection.
 */
export function connect(url, onEvent, Socket = globalThis.WebSocket) {
  const socket = new Socket(url);
  socket.binaryType = 'arraybuffer';
  socket.addEventListener('open', () => onEvent({ case: 'open' }));
  socket.addEventListener('message', (e) => {
    try {
      onEvent(decode(e.data));
    } catch (err) {
      console.error('bad server message', err);
    }
  });
  socket.addEventListener('close', () => onEvent({ case: 'close' }));
  return {
    send(bytes) {
      if (socket.readyState === Socket.OPEN) socket.send(bytes);
    },
    close() {
      socket.close();
    },
  };
}
