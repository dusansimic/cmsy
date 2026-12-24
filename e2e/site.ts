// The example site examples/astro-site: a copy of it, its build and its server.
import { execFile, spawn } from "node:child_process";
import { cp, mkdir, mkdtemp, readdir, readFile, rm, symlink, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { basename, join } from "node:path";
import { fileURLToPath } from "node:url";
import { stripVTControlCharacters } from "node:util";
import { expect } from "./fixtures.ts";

const example = fileURLToPath(new URL("../examples/astro-site/", import.meta.url));
// What a use of the example in the checkout can leave there.
const LEFT_OUT = new Set(["node_modules", "dist", ".astro", ".env"]);

/** The environment of the site. It has no CMSY_ variable of the person who runs the tests. */
function environment(settings: Record<string, string>) {
  const env: NodeJS.ProcessEnv = {
    ...Object.fromEntries(
      Object.entries(process.env).filter(([name]) => !name.startsWith("CMSY_")),
    ),
    ...settings,
    ASTRO_TELEMETRY_DISABLED: "1",
    FORCE_COLOR: "0",
  };
  delete env.NO_COLOR;
  delete env.NODE_ENV;
  return env;
}

/**
 * A copy of the example in its own folder, so that each test has its own cache
 * and output. settings are the variables of .env.example.
 */
export async function copySite(settings: Record<string, string>) {
  const folder = await mkdtemp(join(tmpdir(), "cmsy-site-"));
  const remove = () => rm(folder, { recursive: true, force: true });
  await cp(example, folder, {
    recursive: true,
    filter: (source) => source === example || !LEFT_OUT.has(basename(source)),
  });
  // A link for each package, not one for the folder: Astro keeps its cache in
  // node_modules.
  await mkdir(join(folder, "node_modules"));
  for (const name of await readdir(join(example, "node_modules"))) {
    if (!name.startsWith(".")) {
      await symlink(join(example, "node_modules", name), join(folder, "node_modules", name));
    }
  }
  const env = environment(settings);

  /** Runs a command of astro. It gives the output and the exit code. */
  const astro = (...args: string[]) =>
    new Promise<{ code: number; output: string }>((resolve) => {
      execFile(
        process.execPath,
        [join(folder, "node_modules/astro/bin/astro.mjs"), ...args],
        { cwd: folder, env, timeout: 90_000, killSignal: "SIGKILL", maxBuffer: 10_000_000 },
        (error, stdout, stderr) => {
          const code = error ? (typeof error.code === "number" ? error.code : -1) : 0;
          resolve({ code, output: stripVTControlCharacters(stdout + stderr) });
        },
      );
    });

  return {
    folder,
    astro,
    /** Builds the site and returns the log. */
    async build() {
      const { code, output } = await astro("build");
      expect(code, output).toBe(0);
      return output;
    },
    /** Changes one text of a file of the copy. */
    async edit(path: string, from: string, to: string) {
      const file = join(folder, path);
      const text = await readFile(file, "utf8");
      expect(text).toContain(from);
      await writeFile(file, text.replace(from, to));
    },
    /** A file of the built site. */
    file: (path: string) => readFile(join(folder, "dist", path), "utf8"),
    /** Starts the built server. */
    serve: (port: number, host = "127.0.0.1") => serve(folder, env, port, host),
    [Symbol.asyncDispose]: remove,
  };
}

async function serve(folder: string, env: NodeJS.ProcessEnv, port: number, host: string) {
  const child = spawn(process.execPath, ["dist/server/entry.mjs"], {
    cwd: folder,
    env: { ...env, HOST: host, PORT: String(port) },
    stdio: ["ignore", "pipe", "pipe"],
  });
  let log = "";
  child.stdout.on("data", (data) => (log += String(data)));
  child.stderr.on("data", (data) => (log += String(data)));
  const ended = new Promise<void>((resolve) => child.once("exit", () => resolve()));
  const kill = () => void child.kill("SIGKILL");
  // A test that takes too long does not dispose. The end of the worker does.
  process.once("exit", kill);
  const stop = async () => {
    process.off("exit", kill);
    kill();
    await ended;
  };

  const url = `http://127.0.0.1:${port}`;
  try {
    await expect
      .poll(
        async () => {
          expect(child.exitCode, log).toBeNull();
          return fetch(url).then(
            (response) => response.status,
            () => 0,
          );
        },
        { message: "the server of the site", timeout: 30_000 },
      )
      .toBeGreaterThan(0);
  } catch (error) {
    await stop();
    throw error;
  }
  return { url, log: () => log, [Symbol.asyncDispose]: stop };
}
