/** Rules of the rich text document. This file does not load the editor. */
import type { JsonValue } from "@bufbuild/protobuf";

const maxBytes = 2048;
const maxDecodings = 3;
/** A browser skips some characters and reads "\" as "/". */
const unsafe = /[\p{Cc}\p{White_Space}\\]/u;

function safeAddress(address: string): boolean {
  // "//" goes to another website, so such an address is not relative.
  if (unsafe.test(address) || address.startsWith("//")) {
    return false;
  }
  // A colon before the path, the query and the fragment ends a scheme.
  const head = address.split(/[/?#]/, 1)[0]!;
  const colon = head.indexOf(":");
  return colon < 0 || /^(https?|mailto|tel)$/i.test(head.slice(0, colon));
}

/** A textarea reads its content as text, so no element is made. */
function decodeEntities(text: string): string {
  if (!text.includes("&")) {
    return text;
  }
  const area = document.createElement("textarea");
  area.innerHTML = text;
  return area.value;
}

/**
 * http, https, mailto, tel or a relative address. The server has the same rules
 * (richtext.go). The tests of both use testdata/links.json there. An address
 * that still changes after some decodings is not allowed.
 */
export function isAllowedLink(href: string): boolean {
  if (!href || new TextEncoder().encode(href).length > maxBytes) {
    return false;
  }
  // HTML decodes entities, so each decoded form must also be safe.
  let address = href;
  for (let decodings = 0; decodings <= maxDecodings; decodings++) {
    if (!safeAddress(address)) {
      return false;
    }
    const decoded = decodeEntities(address);
    if (decoded === address) {
      return true;
    }
    address = decoded;
  }
  return false;
}

export interface Node {
  type?: string;
  text?: string;
  attrs?: Record<string, unknown>;
  marks?: Node[];
  content?: Node[];
}

/** The attributes that stay, for each node and mark that has some. */
const attributes: Record<string, string[]> = {
  heading: ["level"],
  orderedList: ["start"],
  link: ["href"],
  image: ["asset"],
};

export function linkAddress(mark: Node): string {
  const href = mark.attrs?.href;
  return typeof href === "string" ? href : "";
}

/** Removes all attributes that the server and the website do not use. */
export function cleanDoc(node: Node): Record<string, JsonValue> {
  const clean: Record<string, JsonValue> = {};
  if (node.type) {
    clean.type = node.type;
  }
  if (node.text !== undefined) {
    clean.text = node.text;
  }
  const attrs = Object.entries(node.attrs ?? {}).filter(
    (entry): entry is [string, string | number] =>
      (attributes[node.type ?? ""] ?? []).includes(entry[0]) &&
      (typeof entry[1] === "string" || typeof entry[1] === "number") &&
      // The server does not store it.
      !(entry[0] === "start" && entry[1] === 1),
  );
  if (attrs.length > 0) {
    clean.attrs = Object.fromEntries(attrs);
  }
  const marks = node.marks?.filter(
    (mark) => mark.type !== "link" || isAllowedLink(linkAddress(mark)),
  );
  if (marks && marks.length > 0) {
    clean.marks = marks.map(cleanDoc);
  }
  if (node.content) {
    clean.content = node.content.map(cleanDoc);
  }
  return clean;
}
