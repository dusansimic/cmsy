import { availableParallelism } from "node:os";
import { defineConfig, devices } from "@playwright/test";

const ci = Boolean(process.env.CI);

export default defineConfig({
  testDir: "tests",
  globalSetup: "./global-setup.ts",
  fullyParallel: true,
  forbidOnly: ci,
  // The retry only records a trace. A test that passes on the retry still fails the run.
  retries: ci ? 1 : 0,
  failOnFlakyTests: ci,
  globalTimeout: ci ? 10 * 60_000 : 0,
  // A local run leaves two CPU cores free.
  ...(!ci && { workers: Math.max(1, availableParallelism() - 2) }),
  reporter: [[ci ? "github" : "list"], ["html", { open: "never" }]],
  use: {
    // Set by the global setup, or by the caller for a server that already runs.
    ...(process.env.E2E_BASE_URL && { baseURL: process.env.E2E_BASE_URL }),
    trace: "on-first-retry",
  },
  projects: [
    { name: "chromium", use: devices["Desktop Chrome"] },
    // Only with --project, for the nightly runs.
    { name: "firefox", use: devices["Desktop Firefox"], default: false },
    { name: "webkit", use: devices["Desktop Safari"], default: false },
  ],
});
