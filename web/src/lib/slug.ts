/** Makes a slug from a name. The user can change it. */
export function slugify(name: string): string {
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
      .replace(/[^a-z0-9]+/g, "-")
      .replace(/^-+/, "")
      .slice(0, 63)
      .replace(/-+$/, "")
  );
}
