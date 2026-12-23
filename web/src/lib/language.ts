/** The English name of a language code. Empty for an unknown code. */
export function languageName(code: string): string {
  try {
    const names = new Intl.DisplayNames(["en"], { type: "language", fallback: "none" });
    return names.of(code) ?? "";
  } catch {
    // Not a language code.
    return "";
  }
}
