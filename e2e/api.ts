// Calls for the tests of the content API and the webhooks.
import type { APIRequestContext } from "@playwright/test";
import { asTenant, type Entry, rpc, type Tenant } from "./fixtures.ts";

export interface Webhook {
  id: string;
  secret: string;
}

export interface WebhookSettings {
  url: string;
  name?: string;
  events?: string[];
  collectSeconds?: number;
  enabled?: boolean;
}

export async function createWebhook(
  request: APIRequestContext,
  tenant: Tenant,
  settings: WebhookSettings,
): Promise<Webhook> {
  const { webhook, secret } = await rpc<{ webhook: { id: string }; secret: string }>(
    request,
    "WebhookService/CreateWebhook",
    {
      settings: {
        name: "Build",
        events: [
          "WEBHOOK_EVENT_ENTRY_PUBLISHED",
          "WEBHOOK_EVENT_ENTRY_UNPUBLISHED",
          "WEBHOOK_EVENT_ENTRY_DELETED",
        ],
        collectSeconds: 0,
        enabled: true,
        ...settings,
      },
    },
    asTenant(tenant),
  );
  return { id: webhook.id, secret };
}

export async function createToken(
  request: APIRequestContext,
  tenant: Tenant,
  kind: "PUBLISHED" | "PREVIEW" = "PUBLISHED",
  token: { name?: string; expiresAt?: string } = {},
): Promise<string> {
  const { secret } = await rpc<{ secret: string }>(
    request,
    "ApiTokenService/CreateApiToken",
    { name: "Website", kind: `API_TOKEN_KIND_${kind}`, ...token },
    asTenant(tenant),
  );
  return secret;
}

/** Publishes the languages of an entry. A type without languages has none. */
export async function publish(
  request: APIRequestContext,
  tenant: Tenant,
  { id, revision }: Entry,
  locales: string[] = [],
): Promise<Entry> {
  const { entry } = await rpc<{ entry: Entry }>(
    request,
    "EntryService/PublishEntry",
    { id, revision, locales },
    asTenant(tenant),
  );
  return entry;
}

export async function unpublish(
  request: APIRequestContext,
  tenant: Tenant,
  { id, revision }: Entry,
  locales: string[] = [],
): Promise<Entry> {
  const { entry } = await rpc<{ entry: Entry }>(
    request,
    "EntryService/UnpublishEntry",
    { id, revision, locales },
    asTenant(tenant),
  );
  return entry;
}

export interface ApiEntry {
  id: string;
  type: string;
  locale: string | null;
  status?: string;
  fields: Record<string, unknown>;
}

export interface Answer {
  status: number;
  code?: string;
  data: ApiEntry[];
  deleted: string[];
  next: string;
  more: boolean;
}

/**
 * Reads the content API as the build of a website does: with fetch of Node,
 * without the cookies of a browser.
 */
export async function read(
  baseURL: string,
  tenant: Tenant,
  path: string,
  token?: string,
): Promise<Answer> {
  const response = await fetch(`${baseURL}/api/v1/${tenant.slug}/${path}`, {
    ...(token && { headers: { Authorization: `Bearer ${token}` } }),
  });
  const body: Partial<Answer> = await response.json();
  return { data: [], deleted: [], next: "", more: false, ...body, status: response.status };
}
