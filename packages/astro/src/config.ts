/** The options that both loaders have, and their checks. */
import { CmsyError } from "./error.js";

export interface CmsyOptions {
  /** The address of the cmsy server, for example `https://cms.example.com`. */
  url: string;
  /** The name of the tenant in the address of the API. */
  tenant: string;
  /** An API token. Without it, only the published entries of public types can be read. */
  token?: string | undefined;
  /** The API name of the content type. */
  type: string;
  /** The language. Without it, the default language of the tenant. */
  locale?: string | undefined;
  /** An entry without the language comes in the default language. */
  fallback?: "default" | undefined;
  /** Read only these fields. */
  fields?: readonly string[] | undefined;
  /** The rich text field that `render()` and `<Content />` show. */
  body?: string | undefined;
}

export const NAME_PATTERN = /^[a-z][a-z0-9_]{0,39}$/;
export const TENANT_PATTERN = /^[a-z0-9]+(-[a-z0-9]+)*$/;
export const UUID_PATTERN = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

function serverAddress(loader: string, url: unknown): string {
  if (typeof url !== "string" || url === "") {
    throw new CmsyError(`${loader}: the option "url" is missing. Is its environment variable set?`);
  }
  let parsed: URL;
  // The messages do not repeat the value: an address can have a password.
  try {
    parsed = new URL(url);
  } catch {
    throw new CmsyError(`${loader}: the option "url" is not an address.`);
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
    throw new CmsyError(`${loader}: the option "url" must start with http:// or https://.`);
  }
  if (parsed.username || parsed.password || parsed.search || parsed.hash) {
    throw new CmsyError(
      `${loader}: the option "url" must not have a user name, a password, "?" or "#".`,
    );
  }
  return parsed.origin + parsed.pathname.replace(/\/+$/, "");
}

/** Gives the options in their final form, or throws for a wrong one. */
export function checkOptions(loader: string, options: CmsyOptions) {
  const base = serverAddress(loader, options.url);
  const { tenant, type, locale, fallback, fields, body } = options;
  const fail = (message: string) => new CmsyError(`${loader}: ${message}`);
  if (typeof tenant !== "string" || tenant === "") {
    throw fail('the option "tenant" is missing. Is its environment variable set?');
  }
  if (tenant.length > 63 || !TENANT_PATTERN.test(tenant)) {
    throw fail('the option "tenant" has only lower-case letters, digits and "-".');
  }
  if (typeof type !== "string" || !NAME_PATTERN.test(type)) {
    throw fail('the option "type" must be the API name of a content type.');
  }
  // An empty variable in a .env file means no token.
  const token = options.token || undefined;
  // A header cannot have other characters, and the error of fetch would show the token.
  if (token !== undefined && !/^[!-~]+$/.test(token)) {
    throw fail('the option "token" has a space, a new line or another wrong character.');
  }
  if (locale !== undefined && !/^[A-Za-z0-9-]+$/.test(locale)) {
    throw fail('the option "locale" is not a language code.');
  }
  if (fallback !== undefined && fallback !== "default") {
    throw fail('the only value of the option "fallback" is "default".');
  }
  if (fields && (fields.length === 0 || !fields.every((name) => NAME_PATTERN.test(name)))) {
    throw fail('the option "fields" is a list of field names, and it is not empty.');
  }
  if (body !== undefined && !NAME_PATTERN.test(body)) {
    throw fail('the option "body" must be the name of a field.');
  }
  if (body !== undefined && fields && !fields.includes(body)) {
    throw fail(`the field "${body}" of the option "body" must also be in "fields".`);
  }
  return { base, tenant, token, type, locale, fallback, fields, body };
}

export type Config = ReturnType<typeof checkOptions>;

/** The parameters that each request of entries has. */
export function entryParams(config: Config): URLSearchParams {
  const params = new URLSearchParams({ richtext: "html" });
  if (config.locale) params.set("locale", config.locale);
  if (config.fallback) params.set("fallback", config.fallback);
  if (config.fields) params.set("fields", config.fields.join(","));
  return params;
}
