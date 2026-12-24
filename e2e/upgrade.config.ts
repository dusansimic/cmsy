// The upgrade from the last release with data: "mise run test:upgrade". The test
// starts its own containers, and uses no browser.
import { defineConfig } from "@playwright/test";

export default defineConfig({
  testDir: "upgrade",
  // The test starts the containers two times.
  timeout: 10 * 60_000,
  workers: 1,
  reporter: [[process.env.CI ? "github" : "list"]],
});
