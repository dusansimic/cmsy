// Files of the tests of the media library, and the calls with them.
import { readFileSync, truncateSync, writeFileSync } from "node:fs";
import { crc32, deflateSync } from "node:zlib";
import type { APIRequestContext, Locator, Page } from "@playwright/test";
import { asTenant, expect, rpc, type Tenant } from "./fixtures.ts";
import { pictures } from "./pictures.ts";

/** A picture of pictures.ts, or a file of the folder files/. */
export const sample = (name: string) =>
  pictures.get(name) ?? readFileSync(new URL(`files/${name}`, import.meta.url));

const chunk = (kind: string, data: Buffer) => {
  const body = Buffer.concat([Buffer.from(kind, "latin1"), data]);
  const length = Buffer.alloc(4);
  length.writeUInt32BE(data.length);
  const sum = Buffer.alloc(4);
  sum.writeUInt32BE(crc32(body));
  return Buffer.concat([length, body, sum]);
};

function pngOf(width: number, height: number, depth: number, color: number, rows: Buffer) {
  const header = Buffer.alloc(13);
  header.writeUInt32BE(width, 0);
  header.writeUInt32BE(height, 4);
  header.set([depth, color, 0, 0, 0], 8);
  return Buffer.concat([
    Buffer.from("\x89PNG\r\n\x1a\n", "latin1"),
    chunk("IHDR", header),
    chunk("IDAT", deflateSync(rows)),
    chunk("IEND", Buffer.alloc(0)),
  ]);
}

/** A PNG of one color with the given opacity, from 0 to 255. */
export function png(width: number, height: number, rgb = [200, 60, 40], opacity = 255) {
  const pixel = [...rgb, opacity];
  const row = Buffer.from([0, ...Array.from({ length: width }, () => pixel).flat()]);
  return pngOf(width, height, 8, 6, Buffer.concat(Array.from({ length: height }, () => row)));
}

/** A small PNG that claims 20,000 x 20,000 pixels of one bit each. */
export const hugePng = () => pngOf(20_000, 20_000, 1, 0, Buffer.alloc(2501 * 20_000));

/** A PDF of one page with the text. */
export function pdf(text: string) {
  const stream = `BT /F1 36 Tf 40 700 Td (${text}) Tj ET`;
  const objects = [
    "<< /Type /Catalog /Pages 2 0 R >>",
    "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
    "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R " +
      "/Resources << /Font << /F1 5 0 R >> >> >>",
    `<< /Length ${stream.length} >>\nstream\n${stream}\nendstream`,
    "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
  ];
  let out = "%PDF-1.7\n";
  const offsets = objects.map((object, index) => {
    const offset = out.length;
    out += `${index + 1} 0 obj\n${object}\nendobj\n`;
    return String(offset).padStart(10, "0");
  });
  const table = offsets.map((offset) => `${offset} 00000 n \n`).join("");
  const at = out.length;
  out += `xref\n0 ${objects.length + 1}\n0000000000 65535 f \n${table}`;
  out += `trailer\n<< /Size ${objects.length + 1} /Root 1 0 R >>\nstartxref\n${at}\n%%EOF\n`;
  return Buffer.from(out, "latin1");
}

/** A file of zeros that needs no space on the disk. */
export function sparse(path: string, size: number) {
  writeFileSync(path, "");
  truncateSync(path, size);
  return path;
}

/** The pixels of a JPEG, a WebP or an AVIF, from the header. */
export function dimensions(data: Buffer): [width: number, height: number] {
  if (data.readUInt16BE(0) === 0xffd8) {
    for (let at = 2; at < data.length; at += 2 + data.readUInt16BE(at + 2)) {
      const marker = data.readUInt8(at + 1);
      // A start of frame.
      if (marker >= 0xc0 && marker <= 0xc2) {
        return [data.readUInt16BE(at + 7), data.readUInt16BE(at + 5)];
      }
    }
  }
  const kind = data.toString("latin1", 12, 16);
  if (kind === "VP8 ") {
    return [data.readUInt16LE(26) & 0x3fff, data.readUInt16LE(28) & 0x3fff];
  }
  if (kind === "VP8L") {
    const bits = data.readUInt32LE(21);
    return [(bits & 0x3fff) + 1, ((bits >> 14) & 0x3fff) + 1];
  }
  if (kind === "VP8X") {
    return [data.readUIntLE(24, 3) + 1, data.readUIntLE(27, 3) + 1];
  }
  // AVIF: the box with the size of the picture.
  const at = data.indexOf("ispe");
  expect(at, "a picture with a size").toBeGreaterThan(0);
  return [data.readUInt32BE(at + 8), data.readUInt32BE(at + 12)];
}

export interface Asset {
  id: string;
  version: number;
  revision: string;
  kind: string;
  fileName: string;
  mimeType: string;
  size: string;
  width?: number;
  height?: number;
  url: string;
  resizable?: boolean;
  inUse?: boolean;
  focus?: { x?: number; y?: number };
  altTexts?: { locale: string; text: string }[];
}

/** An upload with the session of the request. id is for a new version. */
export async function send(
  request: APIRequestContext,
  tenant: Tenant,
  name: string,
  data: Buffer,
  id?: string,
  headers: Record<string, string> = {},
) {
  const response = await request.post(`/upload/${tenant.slug}${id ? `/${id}` : ""}`, {
    data,
    headers: {
      "Cmsy-File-Name": encodeURIComponent(name),
      "Content-Type": "application/octet-stream",
      ...headers,
    },
  });
  const type = response.headers()["content-type"] ?? "";
  const answer: { asset?: Asset; error?: string } = type.includes("json")
    ? await response.json()
    : {};
  return { status: response.status(), ...answer };
}

export async function upload(
  request: APIRequestContext,
  tenant: Tenant,
  name: string,
  data: Buffer,
): Promise<Asset> {
  const { status, asset, error } = await send(request, tenant, name, data);
  expect(status, `upload of ${name}: ${error}`).toBe(200);
  return asset!;
}

export async function getAsset(request: APIRequestContext, tenant: Tenant, id: string) {
  const { asset } = await rpc<{ asset: Asset }>(
    request,
    "AssetService/GetAsset",
    { id },
    asTenant(tenant),
  );
  return asset;
}

export async function listAssets(request: APIRequestContext, tenant: Tenant, data: object = {}) {
  const { assets = [] } = await rpc<{ assets?: Asset[] }>(
    request,
    "AssetService/ListAssets",
    data,
    asTenant(tenant),
  );
  return assets;
}

/** The files of the hidden input of an upload button. */
export const fileInput = (within: Page | Locator) => within.locator('input[type="file"]');

/** The tiles of the library or of the picker. */
export const tiles = (within: Page | Locator) =>
  within.getByRole("list", { name: "Files" }).getByRole("listitem");

/** One upload in the list of uploads. */
export const uploadRow = (within: Page | Locator, name: string) =>
  within.getByRole("list", { name: "Uploads" }).getByRole("listitem").filter({ hasText: name });
