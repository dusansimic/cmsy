import type { Scope } from "@/api/scopes";

export const slugPattern = /^[a-z0-9]+(-[a-z0-9]+)*$/;

/** The first page of an account. */
export function homePath(scope: Scope): string {
  return scope.deployment ? "/admin" : `/t/${scope.tenant}`;
}

export function loginPath(scope: Scope): string {
  return `${homePath(scope)}/login`;
}

/**
 * The page after a login. Only a local page of the same account is allowed, so
 * that a link cannot send the user to another site.
 */
export function returnPath(next: string | null, scope: Scope): string {
  const home = homePath(scope);
  if (!next || next.includes("\\")) {
    return home;
  }
  // Any base works: it only shows if the address stays on the same host.
  const base = "http://local.invalid";
  const { pathname, search, origin } = new URL(next, base);
  const local = next.startsWith("/") && origin === base;
  const inHome = pathname === home || pathname.startsWith(`${home}/`);
  return local && inHome && pathname !== loginPath(scope) ? pathname + search : home;
}
