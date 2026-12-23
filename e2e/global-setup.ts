import { existsSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { freePorts, startStack } from "./stack.ts";

/**
 * Starts the image CMSY_IMAGE with Postgres, S3 and the test login provider, and
 * returns the teardown.
 */
export default async function globalSetup() {
  const binary = fileURLToPath(new URL("../server/bin/oidctest", import.meta.url));
  if (!existsSync(binary)) {
    throw new Error("build the test login provider first: mise run build:oidctest");
  }
  const [port, oidcPort] = await freePorts(2);
  // Compose reads the first two. The tests read the addresses.
  Object.assign(process.env, {
    E2E_PORT: String(port),
    E2E_OIDC_PORT: String(oidcPort),
    E2E_BASE_URL: `http://localhost:${port}`,
    E2E_OIDC_URL: `http://localhost:${oidcPort}`,
  });
  return startStack("e2e", ["compose.e2e.yml", "compose.oidctest.yml"], "server.log");
}
