/** Small rules of assets. This file has no React code. */
import { type Asset, AssetKind } from "@/gen/cmsy/v1/media_pb";

export const assetKinds = [
  AssetKind.IMAGE,
  AssetKind.VIDEO,
  AssetKind.AUDIO,
  AssetKind.FILE,
] as const;

const keys = {
  [AssetKind.IMAGE]: "image",
  [AssetKind.VIDEO]: "video",
  [AssetKind.AUDIO]: "audio",
  [AssetKind.FILE]: "file",
} as const;

const byKind: Partial<Record<number, (typeof keys)[keyof typeof keys]>> = keys;

/** The name of a kind in the addresses and in the messages. */
export const kindKey = (kind: AssetKind) => byKind[kind] ?? "file";

export const kindOfKey = (key: string): AssetKind | undefined =>
  assetKinds.find((kind) => keys[kind] === key);

/** A field without kinds accepts all. */
export const accepts = (kinds: AssetKind[], kind: AssetKind) =>
  kinds.length === 0 || kinds.includes(kind);

/**
 * The value of "accept" of a file input. It is only a help for the user: the
 * server reads the kind from the content.
 */
export const acceptAttribute = (kinds: AssetKind[]) =>
  kinds.length === 0 || kinds.includes(AssetKind.FILE)
    ? undefined
    : kinds.map((kind) => `${kindKey(kind)}/*`).join(",");

/** The address of a smaller copy of a picture. */
export const resized = (url: string, width: number) => `${url}?w=${width}&format=webp`;

export const altText = (asset: Asset, locale: string) =>
  asset.altTexts.find((alt) => alt.locale === locale)?.text ?? "";
