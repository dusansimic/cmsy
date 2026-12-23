import { createClient } from "@connectrpc/connect";
import { expect, test, vi } from "vitest";
import { SystemService } from "../gen/cmsy/v1/system_pb";
import { createTransport } from "./transport";

test("reads with GET from the /rpc path of the same origin", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>(() =>
    Promise.resolve(Response.json({ version: "1.2.3" })),
  );

  const response = await createClient(SystemService, createTransport([], fetch)).getInfo({});

  expect(response.version).toBe("1.2.3");
  expect(fetch).toHaveBeenCalledTimes(1);
  const [url, init] = fetch.mock.calls[0]!;
  expect(url).toMatch(/^\/rpc\/cmsy\.v1\.SystemService\/GetInfo\?/);
  expect(init?.method).toBe("GET");
});
