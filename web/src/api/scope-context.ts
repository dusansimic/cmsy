import { createContext, useContext } from "react";
import type { Scope, Scopes } from "./scopes";

export const ScopesContext = createContext<Scopes | null>(null);

export const ScopeContext = createContext<Scope>({});

export function useScopes(): Scopes {
  const scopes = useContext(ScopesContext);
  if (!scopes) {
    throw new Error("ScopesContext is missing");
  }
  return scopes;
}

/** The scope of the nearest ScopeProvider. */
export function useScope(): Scope {
  return useContext(ScopeContext);
}
