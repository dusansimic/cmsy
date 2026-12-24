import { getSecret } from "astro:env/server";

/** The options that all collections have. getSecret reads the variable when the code runs. */
export const server = {
  url: getSecret("CMSY_URL") ?? "",
  tenant: getSecret("CMSY_TENANT") ?? "bakery",
  token: getSecret("CMSY_TOKEN"),
};
