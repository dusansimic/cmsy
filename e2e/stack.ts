import { execFileSync, type StdioOptions } from "node:child_process";
import { createHash, randomBytes } from "node:crypto";
import { closeSync, mkdirSync, openSync } from "node:fs";
import { createServer, type Server } from "node:net";
import { fileURLToPath } from "node:url";

const deploy = new URL("../deploy/", import.meta.url);
const results = new URL("test-results/", import.meta.url);
const composeFile = (name: string) => fileURLToPath(new URL(name, deploy));

/** Ports that are free now, on the host. */
export async function freePorts(count: number): Promise<number[]> {
  // All are open at the same time, so that they differ.
  const servers = await Promise.all(
    Array.from(
      { length: count },
      () =>
        new Promise<Server>((resolve, reject) => {
          const server = createServer();
          server.once("error", reject);
          server.listen(0, "127.0.0.1", () => resolve(server));
        }),
    ),
  );
  const ports = servers.map((server) => {
    const address = server.address();
    if (!address || typeof address === "string") {
      throw new Error("the server has no port");
    }
    return address.port;
  });
  await Promise.all(servers.map((server) => new Promise((resolve) => server.close(resolve))));
  return ports;
}

/** Runs docker compose with files of deploy/, and returns the output if stdio keeps it. */
export function compose(project: string, files: string[], args: string[], stdio: StdioOptions) {
  const fileArgs = files.flatMap((file) => ["--file", composeFile(file)]);
  return execFileSync("docker", ["compose", "--project-name", project, ...fileArgs, ...args], {
    stdio,
    encoding: "utf8",
  });
}

/** Runs a command of cmsy in its container, and returns the output. */
export function cmsyCommand(...args: string[]): string {
  return compose(
    process.env.E2E_COMPOSE_PROJECT ?? "",
    ["compose.e2e.yml"],
    ["exec", "--no-TTY", "cmsy", "cmsy", ...args],
    ["ignore", "pipe", "inherit"],
  );
}

/**
 * Starts the containers of the compose files in deploy/. stop writes their log to
 * test-results/{log} and removes them with their data.
 */
export function startStack(name: string, files: string[], log: string) {
  // One project for each worktree and run, so that two runs share nothing.
  const worktree = createHash("sha256").update(composeFile(".")).digest("hex").slice(0, 8);
  const project = `cmsy-${name}-${worktree}-${randomBytes(4).toString("hex")}`;
  const run = (args: string[], stdio: StdioOptions = "inherit") =>
    compose(project, files, args, stdio);

  let stopped = false;
  const stop = () => {
    if (stopped) {
      return;
    }
    stopped = true;
    try {
      mkdirSync(results, { recursive: true });
      const file = openSync(new URL(log, results), "w");
      try {
        run(["logs", "--no-color", "--timestamps"], ["ignore", file, file]);
      } finally {
        closeSync(file);
      }
    } finally {
      run(["down", "--volumes"]);
    }
  };

  // Playwright does not call the teardown if the global timeout stops a test that
  // hangs. The exit event is the last chance then.
  process.once("exit", stop);
  // Playwright calls the teardown only if the setup succeeds.
  try {
    run(["up", "--detach", "--wait", "--wait-timeout", "180"]);
    process.env.E2E_COMPOSE_PROJECT = project;
    const output = run(["logs", "--no-color", "cmsy"], ["ignore", "pipe", "inherit"]);
    const setupLink = output.match(/http:\/\/localhost:\d+\/setup#[\w-]+/)?.[0];
    if (!setupLink) {
      const image = process.env.CMSY_IMAGE || "cmsy:dev";
      throw new Error(`the log of cmsy has no setup link: is the image ${image} current?`);
    }
    process.env.E2E_SETUP_LINK = setupLink;
  } catch (error) {
    stop();
    throw error;
  }
  return stop;
}
