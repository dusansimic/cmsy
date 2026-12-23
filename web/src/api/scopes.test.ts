import { onlineManager } from "@tanstack/react-query";
import { afterEach, expect, test } from "vitest";
import { createScopes } from "./scopes";
import { createTransport } from "./transport";

afterEach(() => onlineManager.setOnline(true));

const fail = () => Promise.reject(new Error("no network"));

// Without this, an action waits for the network and its button stays busy.
test("an action without a network ends with its error", async () => {
  onlineManager.setOnline(false);
  for (const options of [undefined, { queries: { retry: false }, mutations: { gcTime: 0 } }]) {
    const { queryClient } = createScopes(createTransport, options).get({});
    const mutation = queryClient.getMutationCache().build(queryClient, { mutationFn: fail });
    await expect(mutation.execute(undefined)).rejects.toThrow("no network");
    await expect(
      queryClient.fetchQuery({ queryKey: ["x"], queryFn: fail, retry: false }),
    ).rejects.toThrow("no network");
  }
});
