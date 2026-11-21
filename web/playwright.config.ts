import { mkdtempSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

import { defineConfig, devices } from '@playwright/test'

// A port apart from the default 8787, so a server left running by `task up`
// is never mistaken for the one under test.
const addr = '127.0.0.1:8797'

export default defineConfig({
  testDir: 'e2e',
  forbidOnly: true,
  retries: 0,
  use: { baseURL: `http://${addr}` },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
  webServer: {
    // From the repository root, where the server finds worlddata/ and the
    // web/dist built by `task e2e`.
    command: 'go run ./cmd/lorekeep serve --provider fake',
    cwd: '..',
    env: { LOREKEEP_ADDR: addr, LOREKEEP_DATA_DIR: mkdtempSync(join(tmpdir(), 'lorekeep-e2e-')) },
    url: `http://${addr}/v1/health`,
    reuseExistingServer: false,
    timeout: 120_000,
  },
})
