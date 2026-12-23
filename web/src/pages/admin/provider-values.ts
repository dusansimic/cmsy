import { ProviderPreset, type ProviderSettings } from "@/gen/cmsy/v1/providers_pb";

export interface ProviderValues {
  preset: string;
  address: string;
  application: string;
  issuer: string;
  clientId: string;
  clientSecret: string;
  buttonLabel: string;
  trustEmails: boolean;
  /** One domain on each line. */
  domains: string;
  enabled: boolean;
}

export const presets = [
  ProviderPreset.AUTHENTIK,
  ProviderPreset.KEYCLOAK,
  ProviderPreset.GOOGLE,
  ProviderPreset.OIDC,
] as const;

/** The preset of the value of a preset option. */
export const toPreset = (value: string): ProviderPreset =>
  presets.find((preset) => String(preset) === value) ?? ProviderPreset.AUTHENTIK;

export function toValues(settings: ProviderSettings | undefined): ProviderValues {
  return {
    preset: String(settings?.preset ?? ProviderPreset.AUTHENTIK),
    address: settings?.address ?? "",
    application: settings?.application ?? "",
    // The server makes the issuer of the other presets. Only "other" edits it.
    issuer: settings?.preset === ProviderPreset.OIDC ? settings.issuer : "",
    clientId: settings?.clientId ?? "",
    clientSecret: "",
    buttonLabel: settings?.buttonLabel ?? "",
    trustEmails: settings?.trustEmails ?? false,
    domains: settings?.allowedDomains.join("\n") ?? "",
    enabled: settings?.enabled ?? true,
  };
}

export function parseDomains(text: string): string[] {
  const domains = text
    .split(/[\s,;]+/)
    .map((domain) => domain.replace(/^@/, "").toLowerCase())
    .filter(Boolean);
  return [...new Set(domains)];
}

export const domainPattern = /^([\p{L}\p{N}]([\p{L}\p{N}-]*[\p{L}\p{N}])?\.)+[\p{L}\p{N}-]{2,}$/u;

/** The fields of the preset. The other fields are not sent. */
export function presetFields(preset: ProviderPreset) {
  return {
    address: preset === ProviderPreset.AUTHENTIK || preset === ProviderPreset.KEYCLOAK,
    application: preset === ProviderPreset.AUTHENTIK || preset === ProviderPreset.KEYCLOAK,
    issuer: preset === ProviderPreset.OIDC,
  };
}

export function toRequest(values: ProviderValues) {
  const preset = toPreset(values.preset);
  const fields = presetFields(preset);
  return {
    preset,
    address: fields.address ? values.address.trim() : "",
    application: fields.application ? values.application.trim() : "",
    issuer: fields.issuer ? values.issuer.trim() : "",
    clientId: values.clientId.trim(),
    clientSecret: values.clientSecret,
    buttonLabel: values.buttonLabel.trim(),
    trustEmails: values.trustEmails,
    allowedDomains: parseDomains(values.domains),
    enabled: values.enabled,
  };
}

/** True if a save changes the issuer. Then the linked accounts are disconnected. */
export function changesIssuer(values: ProviderValues, saved: ProviderSettings): boolean {
  const next = toRequest(values);
  const before = toRequest(toValues(saved));
  return (
    next.preset !== before.preset ||
    next.address !== before.address ||
    next.application !== before.application ||
    next.issuer !== before.issuer
  );
}
