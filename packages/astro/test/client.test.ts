import { createServer, type RequestListener } from "node:http";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { get, LIVE_LIMITS, retryDelay, type Limits } from "../src/client.js";
import { checkOptions } from "../src/config.js";
import { CmsyError, cmsyLiveLoader, cmsyLoader, type CmsyOptions } from "../src/index.js";
import { startServer, TOKEN, type FakeServer } from "./server.js";

let server: FakeServer;
beforeEach(async () => {
  server = await startServer();
});
afterEach(async () => {
  await server.close();
});

const limits: Limits = { timeout: 300, retries: 2, maxWait: 50 };
const config = (more: Partial<CmsyOptions> = {}) =>
  checkOptions("test", {
    url: `${server.url}/`,
    tenant: "bakery",
    token: TOKEN,
    type: "article",
    ...more,
  });
const read = (more: Partial<CmsyOptions> = {}) => get(config(more), limits, "/schema");

/** A server that does not answer like the fake one does. */
async function other(handle: RequestListener) {
  const broken = createServer(handle);
  await new Promise<void>((resolve) => broken.listen(0, "127.0.0.1", resolve));
  const address = broken.address();
  if (typeof address !== "object" || !address) throw new Error("the server has no port");
  return {
    config: config({ url: `http://127.0.0.1:${address.port}` }),
    close: () => {
      broken.closeAllConnections();
      broken.close();
    },
  };
}

describe("options", () => {
  const valid = { url: "https://cms.example.com", tenant: "bakery", type: "article" };

  test.each<[Partial<Record<keyof CmsyOptions, unknown>>, string]>([
    [{ url: undefined }, 'the option "url" is missing. Is its environment variable set?'],
    [{ url: "" }, '"url" is missing'],
    [{ url: "cms.example.com" }, "is not an address"],
    [{ url: "file:///etc" }, "http:// or https://"],
    [{ url: "https://user:secret@cms.example.com" }, "must not have a user name"],
    [{ url: "https://cms.example.com/?a=1" }, "must not have"],
    [{ tenant: undefined }, 'the option "tenant" is missing'],
    [{ tenant: "a/b" }, '"tenant"'],
    [{ type: "../schema" }, '"type"'],
    [{ token: "secret\n" }, '"token"'],
    [{ locale: "a&b" }, '"locale"'],
    [{ fallback: "en" }, '"fallback"'],
    [{ fields: [] }, '"fields"'],
    [{ fields: ["a,b"] }, '"fields"'],
    [{ fields: ["title"], body: "content" }, 'must also be in "fields"'],
  ])("refuses %o", (change, message) => {
    const options = Object.assign<CmsyOptions, object>({ ...valid }, change);
    for (const make of [cmsyLoader, cmsyLiveLoader]) {
      expect(() => make(options)).toThrow(message);
      expect(() => make(options)).not.toThrow("secret");
    }
  });

  test("removes the slash at the end, and takes an empty token as none", () => {
    const result = checkOptions("test", { ...valid, url: "https://example.com/cms/", token: "" });
    expect(result).toMatchObject({ base: "https://example.com/cms", token: undefined });
  });
});

describe("get", () => {
  test("sends the token only in the header", async () => {
    await read();
    const request = server.state.requests[0]!;
    expect(request.authorization).toBe(`Bearer ${TOKEN}`);
    expect(request.query.toString()).toBe("");
  });

  test.each([429, 502, 503, 504])("repeats after %i", async (status) => {
    server.state.queue.push({ status, headers: { "retry-after": "0" } });
    await expect(read()).resolves.toHaveProperty("content_types");
    expect(server.state.requests).toHaveLength(2);
  });

  test("fails after the repeats", async () => {
    server.state.override = () => ({ status: 503, body: { code: "busy" } });
    await expect(read()).rejects.toMatchObject({ status: 503, code: "busy" });
    expect(server.state.requests).toHaveLength(3);
  });

  test.each([400, 401, 403, 404, 410, 500])("does not repeat after %i", async (status) => {
    server.state.override = () => ({ status, body: {} });
    await expect(read()).rejects.toMatchObject({ status });
    expect(server.state.requests).toHaveLength(1);
  });

  test("reads the problem and explains it", async () => {
    server.state.override = () => ({
      status: 400,
      body: { code: "invalid_parameter", detail: `Wrong ${TOKEN}.`, parameter: "sort" },
    });
    const error: unknown = await read().catch((e: unknown) => e);
    expect(error).toBeInstanceOf(CmsyError);
    expect(error).toMatchObject({ code: "invalid_parameter", parameter: "sort" });
    expect(String(error)).toBe(
      "CmsyError: cmsy answered 400 (invalid_parameter) for /api/v1/bakery/schema. Wrong [token]. Parameter: sort.",
    );
  });

  test.each([
    [{ token: "cmsy_pub_wrong" }, 'Check the option "token": it can be wrong'],
    [{ tenant: "other" }, 'Check the options "url", "tenant" and "type".'],
  ])("says which option is wrong for %o", async (more, message) => {
    const error = await read(more).catch((e: unknown) => String(e));
    expect(error).toContain(message);
    expect(error).not.toContain("cmsy_pub_");
  });

  test("says to set a token if no type is public", async () => {
    server.state.publicTypes = false;
    const error = await read({ token: undefined }).catch((e: unknown) => String(e));
    server.state.publicTypes = true;
    expect(error).toContain('Set the option "token", or make the content type public.');
  });

  test("does not follow a redirect", async () => {
    server.state.queue.push({ status: 302, headers: { location: `${server.url}/other` } });
    await expect(read()).rejects.toThrow('Set the option "url" to the final address');
    expect(server.state.requests).toHaveLength(1);
  });

  test("says if the answer is not JSON", async () => {
    server.state.queue.push({ status: 200, body: "<html>" });
    await expect(read()).rejects.toThrow("is not JSON");
  });

  test("repeats a network error, without the token in the text", async () => {
    let requests = 0;
    const broken = await other((request) => {
      requests++;
      request.socket.destroy();
    });
    const error = await get(broken.config, limits, "/schema").catch((e: unknown) => String(e));
    expect(error).toContain("No answer from http://127.0.0.1:");
    expect(error).not.toContain(TOKEN);
    expect(requests).toBe(3);
    broken.close();
  });

  test("has a time limit", async () => {
    const silent = await other(() => {});
    const request = get(silent.config, { timeout: 50, retries: 0, maxWait: 0 }, "/schema");
    await expect(request).rejects.toThrow("No answer");
    silent.close();
  });

  describe("for a page of a visitor", () => {
    const live: Limits = { timeout: 300, retries: 2, maxWait: 50, total: 300 };

    test("does not repeat if the server asks for a longer wait", async () => {
      server.state.override = () => ({ status: 503, headers: { "retry-after": "60" } });
      await expect(get(config(), live, "/schema")).rejects.toMatchObject({ status: 503 });
      expect(server.state.requests).toHaveLength(1);
      // A build waits for its limit and repeats.
      await expect(read()).rejects.toMatchObject({ status: 503 });
      expect(server.state.requests).toHaveLength(4);
    });

    test("does not repeat after a time limit", async () => {
      let requests = 0;
      const silent = await other(() => requests++);
      await expect(get(silent.config, live, "/schema")).rejects.toThrow("No answer");
      expect(requests).toBe(1);
      silent.close();
    });

    test("has a limit for all tries together", async () => {
      let requests = 0;
      // Each answer is slow, and asks for a repeat.
      const slow = await other((_request, response) => {
        requests++;
        setTimeout(() => response.writeHead(503, { "retry-after": "0" }).end(), 120);
      });
      const start = Date.now();
      await expect(
        get(slow.config, { ...live, retries: 20, total: 300 }, "/schema"),
      ).rejects.toThrow(CmsyError);
      expect(Date.now() - start).toBeLessThan(1000);
      expect(requests).toBeLessThan(4);
      slow.close();
    });

    test("waits 15 seconds at most", () => {
      expect(LIVE_LIMITS.total).toBeLessThanOrEqual(15_000);
    });
  });

  test("waits as long as Retry-After says, with a limit", () => {
    expect(retryDelay("2", 0, 60_000)).toBe(2000);
    expect(retryDelay("3600", 0, 3000)).toBe(3000);
    expect(retryDelay(null, 2, 60_000)).toBe(800);
    expect(retryDelay("soon", 1, 60_000)).toBe(400);
    expect(retryDelay(new Date(Date.now() - 1000).toUTCString(), 0, 60_000)).toBe(0);
  });
});
