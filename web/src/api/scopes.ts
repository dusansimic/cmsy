import { Code, ConnectError, type Interceptor, type Transport } from "@connectrpc/connect";
import { MutationCache, QueryCache, QueryClient, type DefaultOptions } from "@tanstack/react-query";
import { isSignedOut } from "./errors";

/** Who calls, and for which tenant. */
export interface Scope {
  /** The caller acts as the deployment admin. */
  deployment?: boolean;
  /** The slug of the tenant of the call. */
  tenant?: string;
}

export function scopeHeaders(scope: Scope): Interceptor {
  return (next) => (request) => {
    if (scope.deployment) {
      request.header.set("Cmsy-Actor", "deployment");
    }
    if (scope.tenant !== undefined) {
      request.header.set("Cmsy-Tenant", scope.tenant);
    }
    return next(request);
  };
}

export interface ScopeClient {
  transport: Transport;
  queryClient: QueryClient;
}

export interface Scopes {
  /** The transport and the cache of one scope. No other scope uses them. */
  get: (scope: Scope) => ScopeClient;
  /** Removes all cached data. Call it at each login and logout. */
  reset: () => void;
  /** Drops the caches of a tenant whose slug is gone. */
  forget: (tenant: string) => void;
  /** The listener runs when a call says that the session is not there. */
  onSignedOut: (listener: (scope: Scope) => void) => () => void;
}

const retryCodes = new Set<Code>([Code.Unavailable, Code.Unknown]);

const defaultOptions: DefaultOptions = {
  queries: {
    retry: (count, error) => count < 1 && retryCodes.has(ConnectError.from(error).code),
  },
  // The variables of a mutation can have a password or a token. Do not keep them.
  mutations: { gcTime: 0 },
};

export function createScopes(
  makeTransport: (interceptors: Interceptor[]) => Transport,
  options: DefaultOptions = defaultOptions,
): Scopes {
  const clients = new Map<string, ScopeClient>();
  const listeners = new Set<(scope: Scope) => void>();

  const get = (scope: Scope): ScopeClient => {
    const key = `${scope.deployment ? "deployment" : ""}/${scope.tenant ?? ""}`;
    let client = clients.get(key);
    if (!client) {
      const check = (error: unknown) => {
        if (isSignedOut(error)) {
          listeners.forEach((listener) => listener(scope));
        }
      };
      client = {
        transport: makeTransport([scopeHeaders(scope)]),
        queryClient: new QueryClient({
          defaultOptions: {
            ...options,
            // Without a network, a request must fail and not wait, so that the
            // page can say so. Queries still load again when it is back.
            queries: { ...options.queries, networkMode: "always", refetchOnReconnect: true },
            mutations: { ...options.mutations, networkMode: "always" },
          },
          queryCache: new QueryCache({ onError: check }),
          mutationCache: new MutationCache({ onError: check }),
        }),
      };
      clients.set(key, client);
    }
    return client;
  };

  return {
    get,
    reset: () => {
      for (const { queryClient } of clients.values()) {
        // Removes the data at once. Queries on the screen load again. Public
        // data, such as the name of a tenant, is the same for every account.
        void queryClient.resetQueries({ predicate: (query) => query.meta?.["public"] !== true });
      }
    },
    forget: (tenant) => {
      for (const key of [`/${tenant}`, `deployment/${tenant}`]) {
        clients.get(key)?.queryClient.clear();
        clients.delete(key);
      }
    },
    onSignedOut: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
}
