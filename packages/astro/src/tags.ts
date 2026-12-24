/**
 * The cache tags. The live loader puts them on its answers, and webhookTags gives
 * the ones that a change makes old.
 *
 * A name of a type cannot start with "_", so "_asset" is not the name of a type.
 */
import { NAME_PATTERN, TENANT_PATTERN, UUID_PATTERN } from "./config.js";
import { CmsyError, isObject } from "./error.js";
import type { Webhook } from "./types.js";

export const tenantTag = (tenant: string) => `cmsy:${tenant}`;
export const typeTag = (tenant: string, type: string) => `cmsy:${tenant}:${type}`;
export const entryTag = (tenant: string, type: string, id: string) =>
  `cmsy:${tenant}:${type}:${id}`;
export const assetsTag = (tenant: string) => `cmsy:${tenant}:_asset`;
export const assetTag = (tenant: string, id: string) => `cmsy:${tenant}:_asset:${id}`;

function matches(pattern: RegExp, value: unknown): value is string {
  return typeof value === "string" && pattern.test(value);
}

/** The tags of one event, or nothing for an event that this version does not know. */
function eventTags(tenant: string, event: unknown): string[] | undefined {
  if (!isObject(event)) return undefined;
  const { type, entry, asset } = event;
  if (type === "entry.published" || type === "entry.unpublished" || type === "entry.deleted") {
    if (
      !isObject(entry) ||
      !matches(NAME_PATTERN, entry["type"]) ||
      !matches(UUID_PATTERN, entry["id"])
    ) {
      return undefined;
    }
    return [typeTag(tenant, entry["type"]), entryTag(tenant, entry["type"], entry["id"])];
  }
  if (type === "asset.changed" && isObject(asset) && matches(UUID_PATTERN, asset["id"])) {
    return [assetsTag(tenant), assetTag(tenant, asset["id"])];
  }
  return undefined;
}

/**
 * The cache tags that a webhook makes old. Give them to `cache.invalidate`.
 * Verify the request with `verifyWebhook` first.
 *
 * ```ts
 * const tags = webhookTags(JSON.parse(body));
 * if (tags.length) await context.cache.invalidate({ tags });
 * ```
 */
export function webhookTags(webhook: Webhook): string[] {
  if (webhook.type === "webhook.test") return [];
  const data: unknown = webhook.data;
  if (!isObject(data) || !matches(TENANT_PATTERN, data["tenant"])) {
    throw new CmsyError("webhookTags: the body is not a webhook of cmsy.");
  }
  const tenant = data["tenant"];
  const all = [tenantTag(tenant)];
  const { events, truncated } = data;
  if (webhook.type !== "content.changed" || truncated === true || !Array.isArray(events)) {
    return all;
  }
  const tags = new Set<string>();
  for (const event of events) {
    const found = eventTags(tenant, event);
    // A change of the schema, or an event of a newer server.
    if (!found) return all;
    for (const tag of found) tags.add(tag);
  }
  return [...tags];
}
