import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { defineConfig } from '@playwright/test';

process.env.E2E_EDIT_DIR ??= join(tmpdir(), `appraisal-e2e-edit-${process.env.E2E_PORT ?? 7797}`);
const port = Number(process.env.E2E_PORT ?? 7797);
export default defineConfig({
  testDir: './e2e', fullyParallel: false, workers: 1,
  use: { baseURL: `http://127.0.0.1:${port}`, headless: true },
  webServer: { command: `bash e2e/seed-and-serve.sh ${port}`, url: `http://127.0.0.1:${port}/api/workspaces`, timeout: 120_000, reuseExistingServer: false },
  projects: [{ name: 'chromium', use: { browserName: 'chromium' } }],
});
