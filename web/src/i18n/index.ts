import { createInstance } from "i18next";
import { initReactI18next } from "react-i18next";
import { en } from "./en";

export const i18n = createInstance();

void i18n.use(initReactI18next).init({
  lng: "en",
  resources: { en: { translation: en } },
  // React escapes the values.
  interpolation: { escapeValue: false },
  // The texts are in the bundle, so they are ready before the first render.
  initAsync: false,
});
