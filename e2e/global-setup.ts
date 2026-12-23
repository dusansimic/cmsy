import { execFileSync, type StdioOptions } from "node:child_process";
import { createHash, randomBytes } from "node:crypto";
import { closeSync, mkdirSync, openSync } from "node:fs";
import { fileURLToPath } from "node:url";

const composeFile = fileURLToPath(new URL("../deploy/compose.e2e.yml", import.meta.url));
const results = new URL("test-results/", import.meta.url);

/**
 * Starts the image CMSY_IMAGE with Postgres and S3, and returns the teardown.
 * With E2E_BASE_URL it starts nothing.
 */
export default function globalSetup() {
  if (process.env.E2E_BASE_URL) {
    return undefined;
  }

  // One project for each worktree and run, so that two runs share nothing.
  const worktree = createHash("sha256").update(composeFile).digest("hex").slice(0, 8);
  const project = `cmsy-e2e-${worktree}-${randomBytes(4).toString("hex")}`;
  const compose = (args: string[], stdio: StdioOptions = "inherit") =>
    execFileSync("docker", ["compose", "-p", project, "-f", composeFile, ...args], {
      stdio,
      encoding: "utf8",
    });

  let stopped = false;
  const stop = () => {
    if (stopped) {
      return;
    }
    stopped = true;
    try {
      mkdirSync(results, { recursive: true });
      const log = openSync(new URL("server.log", results), "w");
      try {
        compose(["logs", "--no-color", "--timestamps"], ["ignore", log, log]);
      } finally {
        closeSync(log);
      }
    } finally {
      compose(["down", "--volumes"]);
    }
  };

  // Playwright does not call the teardown if the global timeout stops a test that
  // hangs. The exit event is the last chance then.
  process.once("exit", stop);
  // Playwright calls the teardown only if the setup succeeds.
  try {
    compose(["up", "--detach", "--wait", "--wait-timeout", "180"]);
    const address = compose(["port", "cmsy", "8080"], ["ignore", "pipe", "inherit"]).trim();
    process.env.E2E_BASE_URL = `http://${address}`;
  } catch (error) {
    stop();
    throw error;
  }
  return stop;
}
