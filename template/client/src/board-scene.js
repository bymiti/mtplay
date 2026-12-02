// The Phaser scene that draws the board and turns clicks into cell indexes.
// It only renders the state it is given; game logic lives in game-state.js.
import Phaser from 'phaser';
import { cellAt } from './game-state.js';

/** Board width and height in pixels. */
export const BOARD_SIZE = 300;

const COLORS = {
  grid: 0x94a3b8,
  x: 0x2563eb,
  o: 0xdc2626,
  win: 0xfacc15,
  hover: 0xe2e8f0,
};

/** Draws the tic-tac-toe board. */
export class BoardScene extends Phaser.Scene {
  /**
   * @param {(cell: number) => void} onCell Called with the clicked cell.
   */
  constructor(onCell) {
    super('board');
    this.onCell = onCell;
    /** @type {{ board: number[], winLine: number[] | null, active: boolean }} */
    this.view = { board: Array(9).fill(0), winLine: null, active: false };
    this.hover = -1;
  }

  /** Sets up drawing and input. */
  create() {
    this.gfx = this.add.graphics();
    // Clicks are read from the DOM event and measured at click time, so a
    // move never waits for the game loop or uses a stale canvas position.
    const canvas = this.game.canvas;
    canvas.addEventListener('pointerdown', (e) => {
      const r = canvas.getBoundingClientRect();
      const cell = cellAt(((e.clientX - r.left) * BOARD_SIZE) / r.width, ((e.clientY - r.top) * BOARD_SIZE) / r.height, BOARD_SIZE);
      if (cell >= 0) this.onCell(cell);
    });
    this.input.on('pointermove', (/** @type {Phaser.Input.Pointer} */ p) => {
      const cell = cellAt(p.x, p.y, BOARD_SIZE);
      if (cell !== this.hover) {
        this.hover = cell;
        this.draw();
      }
    });
    this.draw();
  }

  /**
   * Shows a new board.
   * @param {{ board: number[], winLine: number[] | null, active: boolean }} view
   *   Cells, winning line and whether this player may move.
   */
  show(view) {
    this.view = view;
    if (this.gfx) this.draw();
  }

  /** Redraws everything. */
  draw() {
    const g = this.gfx;
    const s = BOARD_SIZE / 3;
    const pad = s * 0.22;
    const { board, winLine, active } = this.view;
    g.clear();

    if (active && this.hover >= 0 && board[this.hover] === 0) {
      g.fillStyle(COLORS.hover, 1);
      g.fillRect((this.hover % 3) * s, Math.floor(this.hover / 3) * s, s, s);
    }
    if (winLine) {
      g.fillStyle(COLORS.win, 0.45);
      for (const c of winLine) g.fillRect((c % 3) * s, Math.floor(c / 3) * s, s, s);
    }

    g.lineStyle(4, COLORS.grid, 1);
    for (let i = 1; i < 3; i++) {
      g.lineBetween(i * s, 6, i * s, BOARD_SIZE - 6);
      g.lineBetween(6, i * s, BOARD_SIZE - 6, i * s);
    }

    board.forEach((mark, c) => {
      const x = (c % 3) * s;
      const y = Math.floor(c / 3) * s;
      if (mark === 1) {
        g.lineStyle(10, COLORS.x, 1);
        g.lineBetween(x + pad, y + pad, x + s - pad, y + s - pad);
        g.lineBetween(x + s - pad, y + pad, x + pad, y + s - pad);
      } else if (mark === 2) {
        g.lineStyle(10, COLORS.o, 1);
        g.strokeCircle(x + s / 2, y + s / 2, s / 2 - pad);
      }
    });
  }
}
