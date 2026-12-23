import type { en } from "./en";

// With this, a message key that does not exist is a type error.
declare module "i18next" {
  interface CustomTypeOptions {
    resources: { translation: typeof en };
  }
}
