// cmsy sends a request here after content changes.
import { verifyWebhook, webhookTags, WebhookVerificationError } from "@cmsy/astro";
import type { APIRoute } from "astro";
import { getSecret } from "astro:env/server";

export const prerender = false;

export const POST: APIRoute = async ({ request, cache }) => {
  // Read the body as text. A parsed and converted body has an invalid signature.
  const body = await request.text();
  try {
    await verifyWebhook({
      body,
      headers: request.headers,
      secret: getSecret("CMSY_WEBHOOK_SECRET") ?? "",
    });
  } catch (error) {
    if (error instanceof WebhookVerificationError) return new Response(null, { status: 401 });
    throw error;
  }
  // The tags of all pages that the change makes old.
  const tags = webhookTags(JSON.parse(body));
  // Vercel accepts 16 tags in one call.
  for (let i = 0; cache.enabled && i < tags.length; i += 16) {
    await cache.invalidate({ tags: tags.slice(i, i + 16) });
  }
  return new Response(null, { status: 204 });
};
