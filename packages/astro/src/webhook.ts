// Verification of signed webhooks, as described in the Standard Webhooks specification:
// https://github.com/standard-webhooks/standard-webhooks

const TOLERANCE_SECONDS = 5 * 60;
const SECRET_PREFIX = "whsec_";
const SIGNATURE_PREFIX = "v1,";

/** The request is not a webhook that you can trust. Answer it with an error status. */
export class WebhookVerificationError extends Error {
  override name = "WebhookVerificationError";
}

export interface VerifyWebhookInput {
  /**
   * The request body as received. Do not parse it and convert it to text again: a change of one
   * space makes the signature invalid.
   */
  body: string | Uint8Array;
  /** The request headers. */
  headers: Headers;
  /** The signing secret of the webhook. It starts with `whsec_`. */
  secret: string;
}

function decodeBase64(text: string): Uint8Array<ArrayBuffer> {
  return Uint8Array.from(atob(text), (char) => char.charCodeAt(0));
}

function requireHeader(headers: Headers, name: string): string {
  const value = headers.get(name);
  if (!value) {
    throw new WebhookVerificationError(`missing header ${name}`);
  }
  return value;
}

function checkTimestamp(timestamp: string): void {
  if (!/^\d+$/.test(timestamp)) {
    throw new WebhookVerificationError("header webhook-timestamp is not a number");
  }
  // The limit stops a person who records a request and sends it again later.
  const age = Math.floor(Date.now() / 1000) - Number(timestamp);
  if (Math.abs(age) > TOLERANCE_SECONDS) {
    throw new WebhookVerificationError("header webhook-timestamp is too old or in the future");
  }
}

function signedContent(id: string, timestamp: string, body: string | Uint8Array) {
  const encoder = new TextEncoder();
  const prefix = encoder.encode(`${id}.${timestamp}.`);
  const bytes = typeof body === "string" ? encoder.encode(body) : body;
  const content = new Uint8Array(prefix.length + bytes.length);
  content.set(prefix);
  content.set(bytes, prefix.length);
  return content;
}

/** Returns nothing for a signature that is not valid base64. */
function decodeSignature(entry: string): Uint8Array<ArrayBuffer> | undefined {
  if (!entry.startsWith(SIGNATURE_PREFIX)) {
    return undefined;
  }
  try {
    return decodeBase64(entry.slice(SIGNATURE_PREFIX.length));
  } catch {
    return undefined;
  }
}

/**
 * Checks that a webhook request comes from the server that has the secret, and that it is new.
 *
 * Resolves if the request is valid. Rejects with a {@link WebhookVerificationError} if it is not.
 *
 * ```ts
 * const body = await request.text();
 * await verifyWebhook({ body, headers: request.headers, secret });
 * ```
 */
export async function verifyWebhook({ body, headers, secret }: VerifyWebhookInput): Promise<void> {
  const id = requireHeader(headers, "webhook-id");
  const timestamp = requireHeader(headers, "webhook-timestamp");
  const signatures = requireHeader(headers, "webhook-signature");
  checkTimestamp(timestamp);

  const key = await crypto.subtle.importKey(
    "raw",
    decodeBase64(secret.startsWith(SECRET_PREFIX) ? secret.slice(SECRET_PREFIX.length) : secret),
    { name: "HMAC", hash: "SHA-256" },
    false,
    ["verify"],
  );
  const content = signedContent(id, timestamp, body);

  // The header can contain more than one signature, for example when the secret changes.
  for (const entry of signatures.split(" ")) {
    const signature = decodeSignature(entry);
    // `verify` of Web Crypto compares in constant time.
    if (signature && (await crypto.subtle.verify("HMAC", key, signature, content))) {
      return;
    }
  }
  throw new WebhookVerificationError("no signature matches");
}
