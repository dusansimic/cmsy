/** Addresses of smaller pictures, which the cmsy server makes. */
import type { CmsyFile } from "./types.js";

const WIDTHS = [320, 640, 960, 1280, 1920, 2560] as const;
const FORMATS = ["webp", "avif", "jpeg"] as const;

/** The only widths that the server makes. */
export type CmsyImageWidth = (typeof WIDTHS)[number];
export type CmsyImageFormat = (typeof FORMATS)[number];

/** The server does not make a picture larger than the original. */
function useful(width: CmsyImageWidth, original: number | null): CmsyImageWidth {
  if (original === null) return width;
  return WIDTHS.find((w) => w >= original && w <= width) ?? width;
}

/**
 * The address of a picture with a width and a format. The server uses WebP
 * without a format. For a file that it cannot resize, this is the address of
 * the original.
 */
export function imageUrl(
  file: CmsyFile,
  { width, format }: { width?: CmsyImageWidth; format?: CmsyImageFormat } = {},
): string {
  if (width !== undefined && !WIDTHS.includes(width)) {
    throw new RangeError(`imageUrl: the width must be one of ${WIDTHS.join(", ")}.`);
  }
  if (format !== undefined && !FORMATS.includes(format)) {
    throw new RangeError(`imageUrl: the format must be one of ${FORMATS.join(", ")}.`);
  }
  if (!file.resizable || (width === undefined && format === undefined)) return file.url;
  // The server takes a format only with a width.
  const w = useful(width ?? 2560, file.width);
  return `${file.url}?w=${w}${format ? `&format=${format}` : ""}`;
}

export interface CmsyImageAttributes {
  src: string;
  srcset?: string;
  sizes?: string;
  width?: number;
  height?: number;
  alt: string;
  style?: string;
}

/**
 * The attributes of an `<img>` element: `<img {...imageAttributes(file)} />`.
 * `sizes` is `100vw` without the option.
 */
export function imageAttributes(
  file: CmsyFile,
  {
    widths = WIDTHS,
    sizes = "100vw",
    format,
  }: { widths?: readonly CmsyImageWidth[]; sizes?: string; format?: CmsyImageFormat } = {},
): CmsyImageAttributes {
  const attributes: CmsyImageAttributes = { src: file.url, alt: file.alt };
  if (file.width !== null && file.height !== null) {
    attributes.width = file.width;
    attributes.height = file.height;
  }
  if (file.resizable) {
    // Widths above the original give the same picture, so only one of them stays.
    const list = [...new Set(widths.map((w) => useful(w, file.width)))].toSorted((a, b) => a - b);
    const urls = list.map((width) => imageUrl(file, { width, ...(format && { format }) }));
    const largest = urls.at(-1);
    if (largest !== undefined) {
      attributes.src = largest;
      attributes.srcset = list
        .map((w, i) => `${urls[i]} ${Math.min(w, file.width ?? w)}w`)
        .join(", ");
      attributes.sizes = sizes;
    }
  }
  const { x, y } = file.focus;
  // The center is what a browser does without a style.
  if (x !== 0.5 || y !== 0.5) {
    attributes.style = `object-position: ${Number((x * 100).toFixed(2))}% ${Number((y * 100).toFixed(2))}%`;
  }
  return attributes;
}
