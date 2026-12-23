import { setTimeout } from "node:timers/promises";
import { freePorts, startStack } from "./stack.ts";

/** Waits until the provider has read its configuration file. */
async function wait(address: string) {
  const end = Date.now() + 5 * 60_000;
  for (;;) {
    const status = await fetch(address).then(
      (response) => response.status,
      (error: unknown) => String(error),
    );
    if (status === 200) {
      return;
    }
    if (Date.now() > end) {
      throw new Error(`no answer from ${address}: ${status}`);
    }
    await setTimeout(2000);
  }
}

/** Starts cmsy with real Keycloak and authentik, and returns the teardown. */
export default async function globalSetup() {
  const [port, keycloak, authentik] = await freePorts(3);
  Object.assign(process.env, {
    E2E_PORT: String(port),
    E2E_KEYCLOAK_PORT: String(keycloak),
    E2E_AUTHENTIK_PORT: String(authentik),
    E2E_BASE_URL: `http://localhost:${port}`,
    E2E_KEYCLOAK_URL: `http://localhost:${keycloak}`,
    E2E_AUTHENTIK_URL: `http://localhost:${authentik}`,
  });
  const stop = startStack("idp", ["compose.e2e.yml", "compose.idp.yml"], "idp.log");
  try {
    const discovery = "/.well-known/openid-configuration";
    await Promise.all(
      [
        `${process.env.E2E_KEYCLOAK_URL}/realms/cmsy`,
        `${process.env.E2E_AUTHENTIK_URL}/application/o/cmsy`,
        `${process.env.E2E_AUTHENTIK_URL}/application/o/cmsy-nokey`,
      ].map((issuer) => wait(issuer + discovery)),
    );
  } catch (error) {
    stop();
    throw error;
  }
  return stop;
}
