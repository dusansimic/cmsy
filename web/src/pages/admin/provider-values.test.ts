import { create } from "@bufbuild/protobuf";
import { expect, test } from "vitest";
import { ProviderPreset, ProviderSettingsSchema } from "../../gen/cmsy/v1/providers_pb";
import { changesIssuer, parseDomains, toRequest, toValues } from "./provider-values";

const saved = create(ProviderSettingsSchema, {
  preset: ProviderPreset.KEYCLOAK,
  address: "https://id.example.com",
  application: "main",
  issuer: "https://id.example.com/realms/main",
  clientId: "cmsy",
});

test("reads the domains from lines and commas", () => {
  expect(parseDomains("Example.com\n@other.org, example.com\n\n")).toEqual([
    "example.com",
    "other.org",
  ]);
});

test("sends only the fields of the preset", () => {
  const values = { ...toValues(saved), preset: String(ProviderPreset.GOOGLE) };

  expect(toRequest(values)).toMatchObject({ address: "", application: "", issuer: "" });
});

test("tells when a save changes the issuer", () => {
  const values = toValues(saved);

  expect(changesIssuer(values, saved)).toBe(false);
  expect(changesIssuer({ ...values, clientId: "other" }, saved)).toBe(false);
  expect(changesIssuer({ ...values, application: "other" }, saved)).toBe(true);
  expect(changesIssuer({ ...values, preset: String(ProviderPreset.GOOGLE) }, saved)).toBe(true);
});
