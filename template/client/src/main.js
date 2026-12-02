// Entry point: wires the connection, the state reducer, the DOM panels and
// the Phaser board together.
import Phaser from 'phaser';
import './style.css';
import { BOARD_SIZE, BoardScene } from './board-scene.js';
import { connect, wsUrl } from './connection.js';
import { boardText, canPlace, initialState, isMyTurn, myMark, reduce, statusText, timerText } from './game-state.js';
import * as protocol from './protocol.js';

/**
 * Finds a required element.
 * @param {string} id Element id.
 * @returns {HTMLElement} The element.
 */
function $(id) {
  const el = document.getElementById(id);
  if (!el) throw new Error(`missing #${id}`);
  return el;
}

const ui = {
  status: $('status'),
  error: $('error'),
  nameForm: /** @type {HTMLFormElement} */ ($('name-form')),
  nameInput: /** @type {HTMLInputElement} */ ($('name-input')),
  lobbyPanel: $('lobby-panel'),
  me: $('me'),
  findMatch: $('find-match'),
  cancel: $('cancel'),
  playAgain: $('play-again'),
  gamePanel: $('game-panel'),
  players: $('players'),
  timer: $('timer'),
  board: $('board'),
  resign: $('resign'),
  lobbyList: $('lobby-list'),
  chatLog: $('chat-log'),
  chatForm: /** @type {HTMLFormElement} */ ($('chat-form')),
  chatInput: /** @type {HTMLInputElement} */ ($('chat-input')),
};

let state = initialState();

const scene = new BoardScene((cell) => {
  if (!canPlace(state, cell)) return;
  conn.send(protocol.place(cell));
  state = reduce(state, { case: 'placed' });
});

const game = new Phaser.Game({
  type: Phaser.AUTO,
  parent: ui.board,
  width: BOARD_SIZE,
  height: BOARD_SIZE,
  // The board shrinks below BOARD_SIZE on narrow screens; FIT scales the
  // canvas to it, and pointer positions with it. The CSS sizes the board,
  // so Phaser must not resize it (or the page) itself.
  scale: { mode: Phaser.Scale.FIT, expandParent: false },
  backgroundColor: '#ffffff',
  scene,
});

const conn = connect(wsUrl(window.location), (event) => {
  state = reduce(state, event);
  render();
});

ui.nameForm.addEventListener('submit', (e) => {
  e.preventDefault();
  const name = ui.nameInput.value.trim();
  if (name) conn.send(protocol.joinLobby(name));
});

const findMatch = () => {
  conn.send(protocol.queue());
  state = reduce(state, { case: 'queued' });
  render();
};
ui.findMatch.addEventListener('click', findMatch);
ui.playAgain.addEventListener('click', findMatch);

ui.resign.addEventListener('click', () => {
  conn.send(protocol.resign());
});

ui.cancel.addEventListener('click', () => {
  conn.send(protocol.cancelQueue());
  state = reduce(state, { case: 'cancelled' });
  render();
});

ui.chatForm.addEventListener('submit', (e) => {
  e.preventDefault();
  const text = ui.chatInput.value.trim();
  if (text) conn.send(protocol.chat(text));
  ui.chatInput.value = '';
});

/**
 * Shows or hides an element.
 * @param {HTMLElement} el Element.
 * @param {boolean} visible Whether to show it.
 */
function show(el, visible) {
  el.hidden = !visible;
}

/** Brings the page in line with the current state. */
function render() {
  const { phase } = state;
  ui.status.textContent = statusText(state);
  ui.error.textContent = state.error;
  show(ui.error, state.error !== '');

  show(ui.nameForm, phase === 'name');
  show(ui.lobbyPanel, ['lobby', 'queued', 'playing', 'over'].includes(phase));
  show(ui.findMatch, phase === 'lobby');
  show(ui.cancel, phase === 'queued');
  show(ui.playAgain, phase === 'over');
  show(ui.gamePanel, phase === 'playing' || phase === 'over');
  show(ui.resign, phase === 'playing' && state.currentTurn !== '');
  ui.timer.textContent = timerText(state);

  if (state.me) ui.me.textContent = `${state.me.name} · rating ${state.me.elo}`;
  const mark = myMark(state);
  ui.players.textContent = mark
    ? `You are ${mark} · vs ${state.opponent?.name ?? 'opponent'} (${mark === 'X' ? 'O' : 'X'})`
    : '';
  ui.board.dataset.board = boardText(state.board);
  ui.board.dataset.turn = isMyTurn(state) ? 'mine' : 'theirs';
  scene.show({ board: state.board, winLine: state.winLine, active: isMyTurn(state) });

  ui.lobbyList.replaceChildren(
    ...state.lobby.map((p) => {
      const li = document.createElement('li');
      li.textContent = `${p.name} (${p.elo})`;
      return li;
    }),
  );
  ui.chatLog.replaceChildren(
    ...state.chat.map((line) => {
      const li = document.createElement('li');
      const who = document.createElement('strong');
      who.textContent = `${line.name}: `;
      li.append(who, line.text);
      if (line.mine) li.className = 'mine';
      return li;
    }),
  );
  ui.chatLog.scrollTop = ui.chatLog.scrollHeight;
  ui.chatInput.disabled = !['lobby', 'queued', 'playing', 'over'].includes(phase);
  // The board starts hidden and panels above it appear and disappear, so
  // fit the canvas to the board again and re-measure its position.
  game.scale?.refresh();
}

// Tick the turn clock between server messages.
setInterval(() => {
  ui.timer.textContent = timerText(state);
}, 250);

render();
