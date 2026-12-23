// Login with real providers, for the nightly runs: "mise run test:idp".
import { defineConfig } from "@playwright/test";
import base, { device } from "./playwright.config.ts";

export default defineConfig({
  ...base,
  testDir: "idp",
  globalSetup: "./idp-setup.ts",
  // The first pages of a new provider are slow.
  timeout: 90_000,
  workers: 2,
  ...(process.env.CI && { globalTimeout: 15 * 60_000 }),
  projects: [
    { name: "setup", testDir: "tests", testMatch: "setup.ts", use: device },
    { name: "idp", use: device, dependencies: ["setup"] },
  ],
});
