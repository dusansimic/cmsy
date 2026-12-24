// Fails if a production npm dependency of the workspace has a licence that is
// not in ALLOWED_LICENSES. "mise run check:licenses" runs it.
import { execFileSync } from "node:child_process";
import { cssPackageDirs, readManifest } from "./plugin.ts";

const allowed = process.env.ALLOWED_LICENSES?.split(",") ?? [];

/** Reads an SPDX expression. "A OR B" needs one of the two, "A AND B" needs both. */
function isAllowed(expression: string, name: string): boolean {
  // OFL is a licence for fonts.
  const ok = (id: string) =>
    allowed.includes(id) || (id === "OFL-1.1" && name.startsWith("@fontsource"));
  // A person must check an expression with both words.
  if (expression.includes(" AND ") && expression.includes(" OR ")) {
    return false;
  }
  const ids = expression.replace(/[()]/g, "").split(/ (?:AND|OR) /);
  return expression.includes(" OR ") ? ids.some(ok) : ids.every(ok);
}

// The sites in examples/ are not a part of what cmsy ships. Who builds one gets
// its packages from npm.
const list = ["--filter", "!./examples/*", "--recursive", "licenses", "list", "--prod", "--json"];
const json = execFileSync("pnpm", list, { encoding: "utf8" });
const byLicense: Record<string, { name: string }[]> = JSON.parse(json);
const production = Object.entries(byLicense).flatMap(([license, packages]) =>
  packages.map(({ name }) => ({ name, license })),
);
// Some CSS packages are development dependencies, but their CSS is in the bundle.
const css = cssPackageDirs().map(readManifest);

const bad = [...production, ...css].filter(({ name, license }) => !isAllowed(license, name));
for (const { name, license } of bad) {
  console.error(`Licence "${license}" is not allowed: ${name}`);
}
if (production.length === 0 || bad.length > 0) {
  process.exitCode = 1;
}
