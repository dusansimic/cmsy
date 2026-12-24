/** The check of a preview route, which shows drafts. */
import { CmsyError } from "./error.js";

/** The parts of `Astro`, or of the context of an endpoint, that the check uses. */
export interface PreviewContext {
  url: URL;
  response: { headers: Headers };
  /** The route cache. Astro 6 has it only with an experimental option. */
  cache?: { readonly enabled: boolean; set(input: false): void };
}

/** Takes the same time for each wrong value of the same length. */
function isSame(given: string, secret: string): boolean {
  const encoder = new TextEncoder();
  const a = encoder.encode(given);
  const b = encoder.encode(secret);
  let difference = a.length ^ b.length;
  for (let i = 0; i < a.length; i++) difference |= (a[i] ?? 0) ^ (b[i % b.length] ?? 0);
  return difference === 0;
}

/**
 * Says if the address has the preview secret in the parameter `secret`. If it
 * has, the answer is not cached, not indexed and does not send its address on.
 *
 * ```astro
 * if (!checkPreview(Astro, { secret: getSecret("CMSY_PREVIEW_SECRET") })) {
 *   return new Response(null, { status: 404 });
 * }
 * ```
 */
export function checkPreview(
  context: PreviewContext,
  { secret }: { secret: string | undefined },
): boolean {
  if (!secret) {
    throw new CmsyError("checkPreview: the secret is missing. Is its environment variable set?");
  }
  if (!isSame(context.url.searchParams.get("secret") ?? "", secret)) return false;
  const { headers } = context.response;
  headers.set("Cache-Control", "no-store");
  headers.set("X-Robots-Tag", "noindex");
  headers.set("Referrer-Policy", "no-referrer");
  // Without a route cache, a call only logs a warning.
  if (context.cache?.enabled) context.cache.set(false);
  return true;
}
