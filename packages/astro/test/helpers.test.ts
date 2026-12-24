import { describe, expect, test, vi } from "vitest";
import { checkPreview, imageAttributes, imageUrl } from "../src/index.js";
import { media } from "./server.js";

const file = (more: object = {}) => media(1, more);
const url = file().url;

describe("imageUrl", () => {
  test("adds the width and the format", () => {
    expect(imageUrl(file())).toBe(url);
    expect(imageUrl(file(), { width: 640 })).toBe(`${url}?w=640`);
    expect(imageUrl(file(), { width: 640, format: "avif" })).toBe(`${url}?w=640&format=avif`);
    expect(imageUrl(file(), { format: "jpeg" })).toBe(`${url}?w=2560&format=jpeg`);
    // All widths above the original give the same picture.
    expect(imageUrl(file({ width: 700 }), { width: 2560 })).toBe(`${url}?w=960`);
    expect(imageUrl(file({ resizable: false }), { width: 640, format: "webp" })).toBe(url);
  });

  test("refuses other values", () => {
    // @ts-expect-error A width that the server does not make.
    expect(() => imageUrl(file(), { width: 100 })).toThrow("width must be one of");
    // @ts-expect-error A format that the server does not make.
    expect(() => imageUrl(file(), { format: "png" })).toThrow("format must be one of");
  });
});

describe("imageAttributes", () => {
  test("has no useless sizes", () => {
    expect(imageAttributes(file({ width: 1000, height: 500 }))).toEqual({
      src: `${url}?w=1280`,
      srcset: `${url}?w=320 320w, ${url}?w=640 640w, ${url}?w=960 960w, ${url}?w=1280 1000w`,
      sizes: "100vw",
      width: 1000,
      height: 500,
      alt: "A",
    });
  });

  test("takes widths, sizes and a format", () => {
    const result = imageAttributes(file(), { widths: [1920, 640], sizes: "50vw", format: "avif" });
    expect(result.srcset).toBe(`${url}?w=640&format=avif 640w, ${url}?w=1920&format=avif 1920w`);
    expect(result.src).toBe(`${url}?w=1920&format=avif`);
    expect(result.sizes).toBe("50vw");
  });

  test("works without a size and for a file that cannot be resized", () => {
    const result = imageAttributes(file({ width: null, height: null, resizable: false, alt: "" }));
    expect(result).toEqual({ src: url, alt: "" });
    expect(imageAttributes(file({ width: null, height: null })).srcset).toContain("2560w");
  });

  test("moves the picture to the focus point", () => {
    expect(imageAttributes(file({ focus: { x: 0.25, y: 1 } })).style).toBe(
      "object-position: 25% 100%",
    );
  });
});

const context = (query: string, enabled = true) => ({
  url: new URL(`https://site.example.com/preview/article/1${query}`),
  response: { headers: new Headers() },
  cache: { enabled, set: vi.fn<(input: false) => void>() },
});

describe("checkPreview", () => {
  test("accepts the secret and stops the caches", () => {
    const astro = context("?secret=s3cret");
    expect(checkPreview(astro, { secret: "s3cret" })).toBe(true);
    expect(Object.fromEntries(astro.response.headers)).toEqual({
      "cache-control": "no-store",
      "x-robots-tag": "noindex",
      "referrer-policy": "no-referrer",
    });
    expect(astro.cache.set).toHaveBeenCalledExactlyOnceWith(false);
  });

  test("does not call a route cache that is off, or that is missing", () => {
    const astro = context("?secret=s3cret", false);
    expect(checkPreview(astro, { secret: "s3cret" })).toBe(true);
    expect(astro.cache.set).not.toHaveBeenCalled();
    const { url: address, response } = context("?secret=s3cret");
    expect(checkPreview({ url: address, response }, { secret: "s3cret" })).toBe(true);
  });

  test.each(["", "?secret=", "?secret=s3cre", "?secret=s3cretx", "?secret=S3cret"])(
    "refuses %s",
    (query) => {
      const astro = context(query);
      expect(checkPreview(astro, { secret: "s3cret" })).toBe(false);
      expect([...astro.response.headers]).toEqual([]);
    },
  );

  test.each(["", undefined])("fails without a configured secret", (secret) => {
    expect(() => checkPreview(context("?secret="), { secret })).toThrow("the secret is missing");
  });
});
