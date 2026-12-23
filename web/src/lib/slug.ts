/** Makes a slug from a name. The user can change it. */
export function slugify(name: string, separator: "-" | "_" = "-", maxLength = 63): string {
  const atStart = new RegExp(`^${separator}+`);
  const atEnd = new RegExp(`${separator}+$`);
  return (
    name
      .toLowerCase()
      // These letters have no form without a mark.
      .replaceAll("đ", "dj")
      .replaceAll("ß", "ss")
      .replaceAll("ø", "o")
      .replaceAll("ł", "l")
      .normalize("NFKD")
      .replace(/\p{Mark}/gu, "")
      .replace(/[^a-z0-9]+/g, separator)
      .replace(atStart, "")
      .slice(0, maxLength)
      .replace(atEnd, "")
  );
}

/** Makes an API name of a content type or a field. It starts with a letter. */
export function apiName(label: string): string {
  const all = slugify(label, "_", Number.MAX_SAFE_INTEGER);
  return all
    .replace(/^[^a-z]+/, "")
    .slice(0, 40)
    .replace(/_+$/, "");
}
