/** Requests to the content API: the token, the time limit, repeats and errors. */
import type { Config } from "./config.js";
import { CmsyError, isObject } from "./error.js";

export interface Limits {
  /** The longest time of one request, in milliseconds. */
  timeout: number;
  /** How many times a failed request is sent again. */
  retries: number;
  /** The longest wait before a repeat, in milliseconds. */
  maxWait: number;
  /**
   * The longest time of all tries together. With it, a time limit is not repeated,
   * and also not a Retry-After that is longer than maxWait.
   */
  total?: number;
}

/** A build can wait. A page of a visitor cannot. */
export const BUILD_LIMITS: Limits = { timeout: 60_000, retries: 4, maxWait: 60_000 };
export const LIVE_LIMITS: Limits = {
  timeout: 15_000,
  total: 15_000,
  retries: 2,
  maxWait: 3_000,
};

const REPEATED = new Set([429, 502, 503, 504]);

/** The wait before the repeat number `attempt`, which starts with 0. */
export function retryDelay(retryAfter: string | null, attempt: number, maxWait: number): number {
  let wait = 200 * 2 ** attempt;
  if (retryAfter !== null && retryAfter.trim() !== "") {
    // The header has seconds or a date.
    const seconds = Number(retryAfter);
    const given = Number.isNaN(seconds) ? Date.parse(retryAfter) - Date.now() : seconds * 1000;
    if (!Number.isNaN(given)) wait = given;
  }
  return Math.min(Math.max(wait, 0), maxWait);
}

function hint(status: number, code: string | undefined, hasToken: boolean): string {
  if (status === 401 && code === "invalid_token") {
    return 'Check the option "token": it can be wrong, expired, deleted or of another tenant.';
  }
  if (status === 401) {
    return hasToken
      ? 'Check the option "token".'
      : 'Set the option "token", or make the content type public.';
  }
  if (status === 403) return 'Drafts need a preview token. Check the option "token".';
  if (status === 404) return 'Check the options "url", "tenant" and "type".';
  return "";
}

function text(value: unknown): string | undefined {
  return typeof value === "string" ? value : undefined;
}

async function problemError(response: Response, path: string, config: Config): Promise<CmsyError> {
  let body: unknown;
  try {
    body = await response.json();
  } catch {
    body = undefined;
  }
  const problem = isObject(body) ? body : {};
  // The server never sends the token. This is for a proxy that repeats the request.
  const clean = (value: unknown) =>
    config.token ? text(value)?.replaceAll(config.token, "[token]") : text(value);
  const code = clean(problem["code"]);
  const detail = clean(problem["detail"]);
  const parameter = clean(problem["parameter"]);
  const parts = [
    `cmsy answered ${response.status}${code ? ` (${code})` : ""} for ${path}.`,
    detail,
    parameter ? `Parameter: ${parameter}.` : undefined,
    hint(response.status, code, config.token !== undefined),
  ];
  return new CmsyError(parts.filter(Boolean).join(" "), {
    status: response.status,
    ...(code !== undefined && { code }),
    ...(detail !== undefined && { detail }),
    ...(parameter !== undefined && { parameter }),
  });
}

/** Reads a path below the address of the tenant, for example `/schema`. */
export async function get(
  config: Config,
  limits: Limits,
  path: string,
  params?: URLSearchParams,
): Promise<unknown> {
  // The query is not in error messages: its filters can have data of a visitor.
  const shown = `/api/v1/${config.tenant}${path}`;
  const query = params?.toString();
  const address = `${config.base}${shown}${query ? `?${query}` : ""}`;
  const headers: Record<string, string> = { accept: "application/json" };
  if (config.token) headers["authorization"] = `Bearer ${config.token}`;

  const deadline = limits.total === undefined ? undefined : Date.now() + limits.total;
  for (let attempt = 0; ; attempt++) {
    const timeout =
      deadline === undefined
        ? limits.timeout
        : Math.max(Math.min(limits.timeout, deadline - Date.now()), 0);
    let failure: CmsyError;
    let retryAfter: string | null = null;
    try {
      const response = await fetch(address, {
        headers,
        // Never send the token to another address. "error" does not work on all
        // edge runtimes.
        redirect: "manual",
        signal: AbortSignal.timeout(timeout),
      });
      if (response.type === "opaqueredirect" || (response.status >= 300 && response.status < 400)) {
        await response.body?.cancel();
        throw new CmsyError(
          `cmsy answered with a redirect for ${shown}. Set the option "url" to the final address of the server.`,
          { status: response.status },
        );
      }
      if (response.ok) {
        const body = await response.text();
        try {
          return JSON.parse(body) as unknown;
        } catch {
          throw new CmsyError(
            `The answer for ${shown} is not JSON. Is the option "url" the address of a cmsy server?`,
            { status: response.status },
          );
        }
      }
      retryAfter = response.headers.get("retry-after");
      failure = await problemError(response, shown, config);
      if (!REPEATED.has(response.status)) throw failure;
    } catch (error) {
      if (error instanceof CmsyError) throw error;
      // No answer, a connection that broke or a time limit.
      const cause = error instanceof Error ? error : undefined;
      const reason = cause?.cause instanceof Error ? cause.cause.message : cause?.message;
      failure = new CmsyError(
        `No answer from ${config.base} for ${shown}${reason ? `: ${reason}` : ""}.`,
      );
      // Edge runtimes can name a time limit "AbortError".
      const timedOut = cause?.name === "TimeoutError" || cause?.name === "AbortError";
      if (deadline !== undefined && timedOut) throw failure;
    }
    if (attempt >= limits.retries) throw failure;
    const asked = retryDelay(retryAfter, attempt, Infinity);
    const wait = Math.min(asked, limits.maxWait);
    if (deadline !== undefined && (asked > wait || Date.now() + wait >= deadline)) throw failure;
    await new Promise((resolve) => setTimeout(resolve, wait));
  }
}
