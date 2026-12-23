import type { Interceptor, Transport } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";

export function createTransport(
  interceptors: Interceptor[] = [],
  fetch: typeof globalThis.fetch = globalThis.fetch,
): Transport {
  // Calls without side effects use GET, so that they can be cached.
  return createConnectTransport({ baseUrl: "/rpc", useHttpGet: true, fetch, interceptors });
}
