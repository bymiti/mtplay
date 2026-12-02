// Settings shared by the Playwright config and the e2e specs.

/** Port the e2e server listens on. */
export const PORT = 18080;

/**
 * Seconds a player has per move in the e2e server: long enough for the slow
 * steps of a played game, short enough to watch a turn time out.
 */
export const TURN_SECONDS = 8;
