import { defineConfig, devices } from '@playwright/test';
import { PORT, TURN_SECONDS } from './test/e2e/settings.js';

export default defineConfig({
  testDir: 'test/e2e',
  timeout: 60_000,
  fullyParallel: false,
  workers: 1,
  reporter: [['list']],
  use: {
    baseURL: `http://127.0.0.1:${PORT}`,
    trace: 'retain-on-failure',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
  webServer: {
    // Build the server with the freshly built client embedded, then run the
    // binary directly (not `go run`) so stopping it leaves no child behind.
    command: 'go build -o .tmp/bin/tictactoe ../cmd/tictactoe && exec ./.tmp/bin/tictactoe',
    env: { ADDR: `127.0.0.1:${PORT}`, TURN_TIMEOUT: `${TURN_SECONDS}s` },
    url: `http://127.0.0.1:${PORT}/health`,
    reuseExistingServer: false,
    timeout: 120_000,
  },
});
