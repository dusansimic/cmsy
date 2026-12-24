// An installation as a user of a release has it: a folder with the compose files
// and the scripts, and the file .env.
import { spawn } from "node:child_process";
import { createHash, randomBytes, randomInt } from "node:crypto";
import {
  cpSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  openSync,
  closeSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { freePorts } from "../stack.ts";

const deploy = fileURLToPath(new URL("../../deploy/", import.meta.url));
const results = fileURLToPath(new URL("../test-results/", import.meta.url));

/** The environment without the settings of the person who runs the test. */
const environment = Object.fromEntries(
  Object.entries(process.env).filter(
    ([name]) => !/^(CMSY_|COMPOSE_|S3_|POSTGRES_|DATABASE_URL|E2E_)/.test(name),
  ),
);

export type Settings = Record<string, string>;

/** A new password. */
const hex = () => randomBytes(24).toString("hex");

/** New values of .env. The two installations of the test use the same. */
export async function newSettings(): Promise<Settings> {
  const [port, oidcPort, httpPort, httpsPort] = await freePorts(4);
  return {
    CMSY_PUBLIC_URL: `http://localhost:${port}`,
    CMSY_SECRET_KEY: randomBytes(32).toString("base64"),
    POSTGRES_PASSWORD: hex(),
    CMSY_DB_PASSWORD: hex(),
    S3_ACCESS_KEY: hex(),
    S3_SECRET_KEY: hex(),
    CMSY_IMAGE: process.env.CMSY_IMAGE || "cmsy:dev",
    CMSY_PORT: String(port),
    CMSY_HTTP_PORT: String(httpPort),
    CMSY_HTTPS_PORT: String(httpsPort),
    // Two runs at the same time must not use the same network.
    CMSY_PROXY_NET: `10.${randomInt(200, 250)}.${randomInt(256)}`,
    // The receiver of webhooks runs on the host, which has a private address.
    CMSY_WEBHOOK_ALLOW_PRIVATE: "true",
    E2E_OIDC_PORT: String(oidcPort),
    E2E_OIDC_BIN: fileURLToPath(new URL("../../server/bin/oidctest", import.meta.url)),
  };
}

/** What a command wrote, and its exit code. */
export interface Result {
  code: number;
  output: string;
}

/** The output of a command that must work. */
async function ok(running: Promise<Result>, what: string) {
  const result = await running;
  if (result.code !== 0) {
    throw new Error(`${what}: exit code ${result.code}\n${result.output}`);
  }
  return result.output;
}

/** project is only for a folder that uses the project name of another one. */
export function install(name: string, settings: Settings, project?: string) {
  const folder = mkdtempSync(join(tmpdir(), `cmsy-${name}-`));
  cpSync(join(deploy, "compose.example.yml"), join(folder, "compose.yml"));
  for (const file of ["compose.caddy.yml", "backup.sh", "restore.sh", "postgres"]) {
    cpSync(join(deploy, file), join(folder, file), { recursive: true });
  }
  // Only for the tests: the test login provider, and the way to the host.
  writeFileSync(
    join(folder, "compose.test.yml"),
    'services:\n  cmsy:\n    extra_hosts: ["host.docker.internal:host-gateway"]\n',
  );
  const ownName = `cmsy-${name}-${createHash("sha256").update(folder).digest("hex").slice(0, 10)}`;
  const files = ["compose.yml", "compose.test.yml", join(deploy, "compose.oidctest.yml")];

  const env: Settings = {
    ...settings,
    COMPOSE_PROJECT_NAME: project ?? ownName,
    COMPOSE_FILE: files.join(":"),
  };
  const writeEnv = () => {
    // The example file must have each setting that needs a value.
    let text = readFileSync(join(deploy, ".env.example"), "utf8");
    const rest = { ...env };
    text = text.replace(/^([A-Z0-9_]+)=.*$/gm, (line, key: string) => {
      const value = rest[key];
      delete rest[key];
      if (value === undefined) {
        throw new Error(`.env.example has ${line}, and the test has no value for it`);
      }
      return `${key}=${value}`;
    });
    const added = Object.entries(rest).map(([key, value]) => `${key}=${value}\n`);
    writeFileSync(join(folder, ".env"), `${text}\n${added.join("")}`, { mode: 0o600 });
  };
  writeEnv();

  // It does not block, so the test can upload while a script runs.
  async function run(command: string, args: string[], input?: string): Promise<Result> {
    const file = input ? openSync(input, "r") : undefined;
    try {
      const child = spawn(command, args, {
        cwd: folder,
        env: environment,
        stdio: [file ?? "ignore", "pipe", "pipe"],
      });
      const chunks: Buffer[] = [];
      child.stdout!.on("data", (chunk: Buffer) => chunks.push(chunk));
      child.stderr!.on("data", (chunk: Buffer) => chunks.push(chunk));
      const code = await new Promise<number>((resolve, reject) => {
        child.once("error", reject);
        child.once("close", (status) => resolve(status ?? 1));
      });
      return { code, output: Buffer.concat(chunks).toString() };
    } finally {
      if (file !== undefined) {
        closeSync(file);
      }
    }
  }

  const compose = (args: string[], input?: string) => run("docker", ["compose", ...args], input);
  return {
    folder,
    project: env.COMPOSE_PROJECT_NAME,
    compose,
    /** Runs a compose command that must work. */
    docker: (...args: string[]) => ok(compose(args), `docker compose ${args.join(" ")}`),
    up: () =>
      ok(compose(["up", "--detach", "--wait", "--wait-timeout", "180"]), "docker compose up"),
    script: (script: "backup.sh" | "restore.sh", ...args: string[]) =>
      run("sh", [join(folder, script), ...args]),
    /** Adds Caddy, as the guide says. */
    addCaddy() {
      env.COMPOSE_FILE = [...files, "compose.caddy.yml"].join(":");
      env.CMSY_DOMAIN = "localhost";
      env.CMSY_PUBLIC_URL = `https://localhost:${env.CMSY_HTTPS_PORT}`;
      writeEnv();
    },
    /** Writes the log and removes the containers, the volumes and the folder. */
    async remove() {
      if (!existsSync(folder)) {
        return;
      }
      mkdirSync(results, { recursive: true });
      writeFileSync(
        join(results, `${name}.log`),
        (await compose(["logs", "--no-color", "--timestamps"])).output,
      );
      await ok(compose(["down", "--volumes", "--remove-orphans"]), "docker compose down");
      rmSync(folder, { recursive: true, force: true });
    },
  };
}
