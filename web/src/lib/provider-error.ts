import { useTranslation } from "react-i18next";
import { en } from "@/i18n/en";

type Code = keyof typeof en.providerError;

const isCode = (code: string): code is Code => Object.hasOwn(en.providerError, code);

/** The text of the code that the provider callback puts into ?error=. */
export function useProviderErrorText() {
  const { t } = useTranslation();

  // The address can have any text. Only known codes change the message.
  return (code: string) => t(`providerError.${isCode(code) ? code : "unknown"}`);
}
