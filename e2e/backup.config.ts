// Backup and restore with the example compose file and the scripts of deploy/:
// "mise run test:backup". The test starts its own containers, and uses no
// browser.
import { defineConfig } from "@playwright/test";

export default defineConfig({
  testDir: "backup",
  timeout: 6 * 60_000,
  workers: 1,
  reporter: [[process.env.CI ? "github" : "list"]],
});
