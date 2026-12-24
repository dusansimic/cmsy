// The servers of a test on the host: a receiver of webhooks, and a website on
// another origin than cmsy.
import { createHmac, randomBytes, timingSafeEqual } from "node:crypto";
import { createServer, type IncomingHttpHeaders, type RequestListener } from "node:http";
import { expect } from "./fixtures.ts";

async function listen(listener: RequestListener, host: string) {
  const server = createServer(listener);
  await new Promise<void>((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, host, resolve);
  });
  const address = server.address();
  if (!address || typeof address === "string") {
    throw new Error("the server has no port");
  }
  const close = () =>
    new Promise<void>((resolve) => {
      server.close(() => resolve());
      server.closeAllConnections();
    });
  return { port: address.port, close };
}

/** A website with one page. It has no rules of its own about scripts. */
export async function website(html: string) {
  const { port, close } = await listen((_request, response) => {
    response.writeHead(200, { "content-type": "text/html; charset=utf-8" }).end(html);
  }, "127.0.0.1");
  return { url: `http://127.0.0.1:${port}/`, [Symbol.asyncDispose]: close };
}

export interface Hook {
  headers: IncomingHttpHeaders;
  body: string;
}

export interface Event {
  type: string;
  at: string;
  entry?: { id: string; type: string };
  locales?: string[];
}

export const parse = (hook: Hook): { type: string; data: { tenant: string; events: Event[] } } =>
  JSON.parse(hook.body);

/**
 * A receiver of webhooks. cmsy runs in a container, so the receiver listens on
 * all addresses of the host. It takes only requests to its secret path.
 */
export async function receiver() {
  const path = `/hook/${randomBytes(16).toString("hex")}`;
  const requests: Hook[] = [];
  let first: number[] = [];
  let status = 204;
  const { port, close } = await listen((request, response) => {
    if (request.method !== "POST" || request.url !== path) {
      response.writeHead(404).end();
      return;
    }
    const chunks: Buffer[] = [];
    request.on("data", (chunk: Buffer) => chunks.push(chunk));
    request.on("end", () => {
      requests.push({ headers: request.headers, body: Buffer.concat(chunks).toString() });
      response.writeHead(first.shift() ?? status).end();
    });
  }, "0.0.0.0");

  return {
    url: `http://host.docker.internal:${port}${path}`,
    requests,
    /** The status of the answers from now on, after the ones of "once". */
    answer: (next: number, ...once: number[]) => {
      status = next;
      first = once;
    },
    /** The request with the number, from 0. It waits until it is there. */
    async request(number: number): Promise<Hook> {
      await expect
        .poll(() => requests.length, { message: "requests of webhooks", timeout: 30_000 })
        .toBeGreaterThan(number);
      return requests[number]!;
    },
    [Symbol.asyncDispose]: close,
  };
}

/**
 * Checks the signatures of a request, as docs/webhooks.md says: there is one for
 * each of the secrets and no other.
 */
export function expectSigned({ headers, body }: Hook, ...secrets: string[]) {
  const id = String(headers["webhook-id"]);
  const timestamp = String(headers["webhook-timestamp"]);
  expect(Math.abs(Date.now() / 1000 - Number(timestamp))).toBeLessThan(300);
  const signatures = String(headers["webhook-signature"]).split(" ");
  expect(signatures).toHaveLength(secrets.length);
  for (const secret of secrets) {
    expect(secret).toMatch(/^whsec_/);
    const key = Buffer.from(secret.slice("whsec_".length), "base64");
    const sum = createHmac("sha256", key).update(`${id}.${timestamp}.${body}`).digest();
    const expected = Buffer.from(`v1,${sum.toString("base64")}`);
    const found = signatures.some((signature) => {
      const got = Buffer.from(signature);
      return got.length === expected.length && timingSafeEqual(got, expected);
    });
    expect(found, "a signature of the secret").toBe(true);
  }
  expect(headers["content-type"]).toBe("application/json");
  expect(headers["user-agent"]).toBe("cmsy-webhooks");
}
