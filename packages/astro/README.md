# @cmsy/astro

Use content from [cmsy](https://github.com/dusansimic/cmsy), a self-hosted headless CMS, in Astro sites.

This package is in early development. Now it has one function, `verifyWebhook`. The content loaders come later.

## Verify a webhook

cmsy signs each webhook in the [Standard Webhooks](https://www.standardwebhooks.com/) format. Verify the request before you use it, for example before you start a site build.

```ts
// src/pages/api/webhook.ts
import type { APIRoute } from "astro";
import { verifyWebhook, WebhookVerificationError } from "@cmsy/astro";

export const prerender = false;

export const POST: APIRoute = async ({ request }) => {
  // Read the body as text. A parsed and converted body has an invalid signature.
  const body = await request.text();
  try {
    await verifyWebhook({
      body,
      headers: request.headers,
      secret: import.meta.env.CMSY_WEBHOOK_SECRET,
    });
  } catch (error) {
    if (error instanceof WebhookVerificationError) {
      return new Response(null, { status: 401 });
    }
    throw error;
  }
  const event: unknown = JSON.parse(body);
  // Use the event.
  return new Response(null, { status: 204 });
};
```

The function accepts a request that is not more than 5 minutes old. It uses only Web Crypto, so it runs on Node.js and on edge runtimes.

## Licence

BSD-2-Clause
