import { availableParallelism } from "node:os";
import { defineConfig, devices } from "@playwright/test";

const ci = Boolean(process.env.CI);

const browsers = {
  chromium: devices["Desktop Chrome"],
  firefox: devices["Desktop Firefox"],
  webkit: devices["Desktop Safari"],
};
type Browser = keyof typeof browsers;
const isBrowser = (name: string): name is Browser => Object.hasOwn(browsers, name);

/** One browser for each run. The nightly runs set E2E_BROWSER. */
export const browser = process.env.E2E_BROWSER || "chromium";
if (!isBrowser(browser)) {
  throw new Error(`E2E_BROWSER is "${browser}", not chromium, firefox or webkit`);
}
export const device = browsers[browser];

export default defineConfig({
  testDir: "tests",
  globalSetup: "./global-setup.ts",
  fullyParallel: true,
  forbidOnly: ci,
  // Firefox and WebKit are much slower with the checks of axe.
  ...(browser !== "chromium" && { timeout: 60_000 }),
  // In CI, a test that passes on the retry still fails the run. A local run only
  // shows it as flaky: Chromium cancels requests (net::ERR_NETWORK_CHANGED) when
  // any other container on the computer starts or stops. See web/scripts/test.sh.
  retries: 1,
  failOnFlakyTests: ci,
  // The speed of the runners of GitHub differs by half. WebKit needs 8 to 12
  // minutes.
  globalTimeout: ci ? (browser === "chromium" ? 10 : 20) * 60_000 : 0,
  // A local run leaves two CPU cores free, and uses at most six.
  ...(!ci && { workers: Math.max(1, Math.min(6, availableParallelism() - 2)) }),
  reporter: [[ci ? "github" : "list"], ["html", { open: "never" }]],
  use: {
    // Set by the global setup.
    ...(process.env.E2E_BASE_URL && { baseURL: process.env.E2E_BASE_URL }),
    trace: "retain-on-failure",
  },
  projects: [
    // Makes the deployment admin of the new server. All other tests need it.
    { name: "setup", testMatch: "setup.ts", use: device },
    { name: browser, use: device, dependencies: ["setup"] },
    // Changes the password of the deployment admin and ends the sessions, so it
    // runs after all other tests.
    { name: `${browser}-last`, testMatch: "*.last.ts", use: device, dependencies: [browser] },
  ],
});
