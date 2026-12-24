/** The languages of the site. The tenant must have them. */
export const LANGUAGES = ["en", "sr"] as const;

export type Language = (typeof LANGUAGES)[number];

export const LANGUAGE_NAMES: Record<Language, string> = { en: "English", sr: "Srpski" };

export const isLanguage = (value: unknown): value is Language =>
  LANGUAGES.some((language) => language === value);
