import { useTranslation } from "react-i18next";
import { slugPattern } from "@/lib/paths";

interface Input {
  value: string;
}

// The server has the same rules. These only help the user early.
const emailPattern = /^[^\s@]+@[^\s@]+$/;
const localePattern =
  /^[a-z]{2,3}(-[A-Z][a-z]{3})?(-([A-Z]{2}|[0-9]{3}))?(-([a-z0-9]{5,8}|[0-9][a-z0-9]{3}))*$/;

export function useValidators() {
  const { t } = useTranslation();

  const required = ({ value }: Input) => (value.trim() ? undefined : t("validation.required"));
  const max = (length: number) => (value: string) =>
    value.length > length ? t("validation.tooLong", { max: length }) : undefined;

  return {
    required,
    text:
      (length: number) =>
      ({ value }: Input) =>
        required({ value }) ?? max(length)(value),
    optionalText:
      (length: number) =>
      ({ value }: Input) =>
        max(length)(value),
    email: ({ value }: Input) =>
      required({ value }) ??
      (emailPattern.test(value.trim()) ? max(254)(value) : t("validation.email")),
    newPassword: ({ value }: Input) => {
      // The server counts characters, not UTF-16 units.
      const length = Array.from(value).length;
      if (length < 12) {
        return t("validation.passwordShort");
      }
      return length > 128 ? t("validation.passwordLong") : undefined;
    },
    slug: ({ value }: Input) =>
      required({ value }) ?? (slugPattern.test(value) ? max(63)(value) : t("validation.slug")),
    locale: ({ value }: Input) =>
      required({ value }) ?? (localePattern.test(value) ? undefined : t("validation.locale")),
  };
}
