import { TransportProvider } from "@connectrpc/connect-query";
import { QueryClientProvider } from "@tanstack/react-query";
import { type ReactNode, useMemo } from "react";
import { ScopeContext, useScopes } from "./scope-context";

interface Props {
  deployment?: boolean;
  tenant?: string;
  children: ReactNode;
}

/** All calls below use the headers and the cache of this scope. */
export function ScopeProvider({ deployment, tenant, children }: Props) {
  const scopes = useScopes();
  const scope = useMemo(() => ({ deployment, tenant }), [deployment, tenant]);
  const { transport, queryClient } = scopes.get(scope);

  return (
    <ScopeContext.Provider value={scope}>
      <TransportProvider transport={transport}>
        {/* The key gives each scope its own page state, such as form values. */}
        <QueryClientProvider key={`${deployment ?? false}/${tenant ?? ""}`} client={queryClient}>
          {children}
        </QueryClientProvider>
      </TransportProvider>
    </ScopeContext.Provider>
  );
}
