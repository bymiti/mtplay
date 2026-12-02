// End-to-end: two browser contexts play a full game against the real Go
// server, then play again, then one leaves mid-game.
import { expect, test } from '@playwright/test';
import { TURN_SECONDS } from './settings.js';

/** WebSocket frames each page has sent. */
const sent = new Map();

/** Contexts opened by join() in the current test, closed after it. */
const contexts = [];

test.afterEach(async () => {
  await Promise.all(contexts.splice(0).map((c) => c.close()));
});

/**
 * Runs action and checks that the page sent nothing and shows no error.
 * @param {import('@playwright/test').Page} page Page.
 * @param {() => Promise<void>} action What to do, such as a click.
 */
async function expectNoSend(page, action) {
  const before = sent.get(page);
  await action();
  // Give a send, and the server's answer to it, time to happen.
  await page.waitForTimeout(300);
  expect(sent.get(page)).toBe(before);
  await expect(page.locator('#error')).toBeHidden();
}

/**
 * Opens the game in a fresh context and joins the lobby.
 * @param {import('@playwright/test').Browser} browser Browser.
 * @param {string} name Display name.
 * @param {{ width: number, height: number }} [viewport] Window size.
 * @returns {Promise<import('@playwright/test').Page>} The page.
 */
async function join(browser, name, viewport) {
  const context = await browser.newContext(viewport ? { viewport } : {});
  contexts.push(context);
  const page = await context.newPage();
  sent.set(page, 0);
  page.on('websocket', (ws) => ws.on('framesent', () => sent.set(page, (sent.get(page) ?? 0) + 1)));
  await page.goto('/');
  await page.getByLabel('Name').fill(name);
  await page.getByRole('button', { name: 'Join' }).click();
  await expect(page.locator('#me')).toContainText(name);
  return page;
}

/**
 * Clicks a cell on the Phaser canvas.
 * @param {import('@playwright/test').Page} page Page.
 * @param {number} cell Cell index 0-8.
 */
async function clickCell(page, cell) {
  const box = await page.locator('#board canvas').boundingBox();
  if (!box) throw new Error('board not visible');
  await page.mouse.click(box.x + (box.width * ((cell % 3) + 0.5)) / 3, box.y + (box.height * (Math.floor(cell / 3) + 0.5)) / 3);
}

/**
 * Waits until both players see a match, and returns them as [X, O].
 * @param {import('@playwright/test').Page} a First player.
 * @param {import('@playwright/test').Page} b Second player.
 * @returns {Promise<import('@playwright/test').Page[]>} Pages in turn order.
 */
async function playersInTurnOrder(a, b) {
  await expect(a.locator('#players')).toContainText('You are');
  await expect(b.locator('#players')).toContainText('You are');
  return (await a.locator('#players').textContent())?.startsWith('You are X') ? [a, b] : [b, a];
}

/**
 * Plays a move once it is that player's turn, and waits for the board to
 * show it on both pages.
 * @param {import('@playwright/test').Page} mover Player to move.
 * @param {import('@playwright/test').Page} other The opponent.
 * @param {number} cell Cell index.
 */
async function move(mover, other, cell) {
  await expect(mover.locator('#status')).toHaveText(/^Your turn/);
  const before = sent.get(mover);
  await clickCell(mover, cell);
  // The frame counter sees real moves, so expectNoSend's check means something.
  await expect.poll(() => sent.get(mover)).toBe(before + 1);
  for (const page of [mover, other]) {
    await expect(page.locator('#board')).toHaveAttribute('data-board', new RegExp(`^.{${cell}}[XO]`));
  }
}

test('two players play to a win, see the result, and play again', async ({ browser }) => {
  const alice = await join(browser, 'Alice');
  const bob = await join(browser, 'Bob');

  await expect(alice.locator('footer')).toHaveText('Made by miti99 with ❤️');
  await expect(alice.locator('footer a')).toHaveAttribute('href', 'https://miti99.com');

  // Lobby chat reaches both players.
  await alice.getByLabel('Chat message').fill('good luck');
  await alice.getByRole('button', { name: 'Send' }).click();
  await expect(bob.locator('#chat-log')).toContainText('Alice: good luck');

  await alice.getByRole('button', { name: 'Find match' }).click();
  await expect(alice.locator('#status')).toHaveText('Searching for an opponent…');
  await bob.getByRole('button', { name: 'Find match' }).click();

  const [x, o] = await playersInTurnOrder(alice, bob);
  await expect(o.locator('#status')).toHaveText(/'s turn$/);
  // Both see the turn clock count down for the player to move.
  await expect(x.locator('#timer')).toHaveText(/^Your time: \d+s$/);
  await expect(o.locator('#timer')).toHaveText(/^.+'s time: \d+s$/);
  // On a desktop screen the board and its canvas are 300px square.
  for (const sel of ['#board', '#board canvas']) {
    const b = await x.locator(sel).boundingBox();
    expect(b && [Math.round(b.width), Math.round(b.height)]).toEqual([300, 300]);
  }

  // A click on an occupied cell or out of turn does nothing: no message is
  // sent and no error shows.
  await move(x, o, 0);
  await expectNoSend(x, () => clickCell(x, 4)); // out of turn
  await expect(o.locator('#status')).toHaveText(/^Your turn/);
  await expectNoSend(o, () => clickCell(o, 0)); // occupied
  await move(o, x, 3);
  await expectNoSend(o, () => clickCell(o, 0)); // out of turn
  await move(x, o, 1);
  await move(o, x, 4);
  await move(x, o, 2); // X completes the top row.

  await expect(x.locator('#status')).toHaveText('You win!');
  await expect(o.locator('#status')).toHaveText('You lose.');
  await expect(x.locator('#board')).toHaveAttribute('data-board', 'XXXOO....');
  await expect(o.locator('#board')).toHaveAttribute('data-board', 'XXXOO....');
  await expect(x.locator('#me')).toContainText('rating 1016');
  await expect(o.locator('#me')).toContainText('rating 984');
  // The lobby list on both pages shows the new ratings too.
  const [aliceRating, bobRating] = x === alice ? [1016, 984] : [984, 1016];
  for (const page of [alice, bob]) {
    await expect(page.locator('#lobby-list li')).toHaveText([`Alice (${aliceRating})`, `Bob (${bobRating})`]);
  }

  // Play again: while searching, the last game's board and opponent are
  // gone; then both are matched into a fresh game.
  await x.getByRole('button', { name: 'Play again' }).click();
  await expect(x.locator('#status')).toHaveText('Searching for an opponent…');
  await expect(x.locator('#players')).toHaveText('');
  await expect(x.locator('#board')).toHaveAttribute('data-board', '.........');
  await expect(x.locator('#game-panel')).toBeHidden();
  await o.getByRole('button', { name: 'Play again' }).click();
  const [x2, o2] = await playersInTurnOrder(x, o);
  for (const page of [x2, o2]) {
    await expect(page.locator('#board')).toHaveAttribute('data-board', '.........');
    await expect(page.getByRole('button', { name: 'Play again' })).toBeHidden();
  }
  await move(x2, o2, 4);
  await expect(o2.locator('#status')).toHaveText(/^Your turn/);
});

test('the remaining player wins when the opponent leaves mid-game', async ({ browser }) => {
  // Both play on a narrow phone screen: the board fits inside the gutters.
  const phone = { width: 320, height: 640 };
  const alice = await join(browser, 'Alice', phone);
  const bob = await join(browser, 'Bob', phone);
  await alice.getByRole('button', { name: 'Find match' }).click();
  await bob.getByRole('button', { name: 'Find match' }).click();
  const [x, o] = await playersInTurnOrder(alice, bob);
  const box = await x.locator('#board').boundingBox();
  expect(box && Math.round(box.x)).toBe(16);
  expect(box && Math.round(phone.width - box.x - box.width)).toBe(16);
  expect(await x.evaluate(() => document.documentElement.scrollWidth)).toBe(phone.width);
  // The canvas scales down with the board instead of being cropped.
  const canvas = await x.locator('#board canvas').boundingBox();
  expect(canvas && Math.round(canvas.width)).toBe(Math.round(box?.width ?? 0));
  // Corner cells map to the right cells on the scaled board.
  await move(x, o, 0);
  await move(o, x, 8);

  await o.context().close();
  await expect(x.locator('#status')).toHaveText('Opponent disconnected. You win!');
  await expect(x.getByRole('button', { name: 'Play again' })).toBeVisible();
});

test('a player may resign at any time', async ({ browser }) => {
  const alice = await join(browser, 'Alice');
  const bob = await join(browser, 'Bob');
  await alice.getByRole('button', { name: 'Find match' }).click();
  await bob.getByRole('button', { name: 'Find match' }).click();
  const [x, o] = await playersInTurnOrder(alice, bob);
  await move(x, o, 4);
  // X resigns on O's turn.
  await x.getByRole('button', { name: 'Resign' }).click();
  await expect(x.locator('#status')).toHaveText('You resigned.');
  await expect(o.locator('#status')).toHaveText('Opponent resigned. You win!');
  for (const page of [x, o]) {
    await expect(page.getByRole('button', { name: 'Resign' })).toBeHidden();
    await expect(page.getByRole('button', { name: 'Play again' })).toBeVisible();
  }
});

test('the player to move loses when their time runs out', async ({ browser }) => {
  const alice = await join(browser, 'Alice');
  const bob = await join(browser, 'Bob');
  await alice.getByRole('button', { name: 'Find match' }).click();
  await bob.getByRole('button', { name: 'Find match' }).click();
  const [x, o] = await playersInTurnOrder(alice, bob);
  const seconds = async () => Number((await x.locator('#timer').textContent())?.match(/(\d+)s$/)?.[1]);
  const start = await seconds();
  expect(start).toBeLessThanOrEqual(TURN_SECONDS);
  // The clock ticks down between server messages.
  await expect.poll(seconds).toBeLessThan(start);
  // X never moves.
  const wait = { timeout: (TURN_SECONDS + 5) * 1000 };
  await expect(x.locator('#status')).toHaveText('You ran out of time.', wait);
  await expect(o.locator('#status')).toHaveText('Opponent ran out of time. You win!');
  await expect(x.locator('#timer')).toBeHidden();
});
