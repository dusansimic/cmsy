/** The loader with the real Astro, against the small server. */
import { execFile } from "node:child_process";
import { cp, mkdir, mkdtemp, readFile, rm, symlink, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { afterAll, beforeAll, describe, expect, test } from "vitest";
import { isObject } from "../src/error.js";
import { article, entry, id, startServer, TOKEN, type FakeServer } from "./server.js";

const run = promisify(execFile);
const root = fileURLToPath(new URL("..", import.meta.url));
const astro = join(root, "node_modules/astro/bin/astro.mjs");
const tsc = join(root, "node_modules/typescript/bin/tsc");

let server: FakeServer;
let folder: string;

/** A folder that finds astro and this package like an installed site. */
async function makeSite(path: string) {
  await mkdir(join(path, "node_modules/@cmsy"), { recursive: true });
  await symlink(join(root, "node_modules/astro"), join(path, "node_modules/astro"));
  await symlink(root, join(path, "node_modules/@cmsy/astro"));
  await writeFile(join(path, "package.json"), '{"type":"module"}\n');
}

/** Texts that the tools of a build replace in the files that they make. */
const MARKS = [
  "__ASTRO_ASSET_IMAGE__abc__",
  "__VITE_PUBLIC_ASSET__abc12345__",
  "__VITE_ASSET__abcdefghijklmnopqrstuv__",
  "__VITE_CSS_URL__abcd__",
  "__VITE_IS_MODERN__",
  "__ASTRO_IMAGE_IMPORT_0",
  "!~{000}~ !~{001}~ !~{002}~ !~{003}~",
  "a '$$server-islands-map$$' b",
  "$$server-islands-map$$",
  "@@ASTRO-LINKS@@",
  `import.meta.env CMSY_TOKEN __astro_import_meta_env${"_".repeat(300)}`,
];

async function command(site: string, script: string, args: string[]) {
  const env = {
    ...process.env,
    ASTRO_TELEMETRY_DISABLED: "1",
    // Vitest sets these. Astro must not think that it runs in a test.
    NODE_ENV: "production",
    VITEST: "",
    CMSY_URL: server.url,
    CMSY_TOKEN: TOKEN,
  };
  const { stdout, stderr } = await run(process.execPath, [script, ...args], { cwd: site, env });
  return stdout + stderr;
}

beforeAll(async () => {
  // The site uses the built package.
  await run(process.execPath, [tsc, "-p", "tsconfig.build.json"], { cwd: root });
  folder = await mkdtemp(join(tmpdir(), "cmsy-astro-"));
  server = await startServer();
  server.publish(article(1, { author: { id: id(2), type: "author" }, content: "<p>Rye</p>" }));
  server.publish(entry(2, "author", { name: "Ana", photo: null }));
  server.publish(entry(3, "settings", { site_name: "Bakery" }));
  // A writer of the CMS cannot make Astro import a file.
  server.publish(
    article(4, {
      title: "__ASTRO_IMAGE_/etc/passwd",
      content: '<p>__ASTRO_IMAGE_="{}"</p><a href="/" title="__ASTRO_IMAGE_=">x</a>',
    }),
  );
  // Nor break the build, or change the text, with a mark of Astro, Vite or Rolldown.
  MARKS.forEach((mark, i) => {
    server.publish(article(10 + i, { title: mark, content: `<p>${mark}</p>` }));
  });
}, 30_000);

afterAll(async () => {
  await server.close();
  await rm(folder, { recursive: true, force: true });
});

describe("astro", () => {
  let site: string;
  const build = () => command(site, astro, ["build"]);
  const page = () => readFile(join(site, "dist/index.html"), "utf8");

  beforeAll(async () => {
    site = join(folder, "site");
    await cp(join(root, "test/fixtures/site"), site, { recursive: true });
    await makeSite(site);
  });

  test("builds the site from the content", { timeout: 30_000 }, async () => {
    const output = await build();
    const count = 2 + MARKS.length;
    expect(output).toContain(`Collection "articles": ${count} changed, 0 deleted (full read).`);
    const html = await page();
    expect(html).toContain("Bakery");
    expect(html).toContain("<p>Rye</p>");
    expect(html).toContain("<p>Ana</p>");
    expect(html).toContain("_\u2060_ASTRO_IMAGE_/etc/passwd");
    expect(html).toContain('<p>_&#95;ASTRO_IMAGE_="{}"</p>');
    // The texts are whole: only the character that cannot be seen is new.
    const seen = html
      .replaceAll("\u2060", "")
      .replace(/&#(\d+);/g, (_, code: string) => String.fromCharCode(Number(code)));
    for (const mark of MARKS) {
      expect(seen).toContain(`<h2>${mark}</h2>`);
      expect(seen).toContain(`<p>${mark}</p>`);
    }
  });

  test("reads only the changes in the next build", { timeout: 30_000 }, async () => {
    server.publish(article(1, { title: "Sourdough", content: "<p>Flour</p>" }));
    server.remove("article", id(4));
    const output = await build();
    expect(output).toContain('Collection "articles": 1 changed, 1 deleted (only changes).');
    expect(output).toContain('Collection "authors": 0 changed, 0 deleted (only changes).');
    const html = await page();
    expect(html).toContain("Sourdough");
    expect(html).toContain("<p>Flour</p>");
    expect(html).not.toContain("passwd");
  });

  test("reads all again after 410", { timeout: 30_000 }, async () => {
    // The server cannot continue from the tokens of the last build.
    const answered = new Set<string>();
    server.state.override = ({ path, query }) => {
      if (!query.has("since") || answered.has(path)) return undefined;
      answered.add(path);
      return { status: 410, body: { code: "sync_expired", status: 410 } };
    };
    const output = await build();
    server.state.override = undefined;
    expect(output).toContain('Collection "articles": cmsy asks to read all entries again.');
    expect(output).toContain('Collection "articles": 0 changed, 0 deleted (full read).');
    expect(await page()).toContain("Sourdough");
  });

  test("types the fields of the collections", { timeout: 30_000 }, async () => {
    await cp(join(root, "test/fixtures/types/correct.ts"), join(site, "src/correct.ts"));
    await command(site, astro, ["sync"]);
    await expect(command(site, tsc, ["-p", "."])).resolves.toBe("");

    await cp(join(root, "test/fixtures/types/wrong.ts"), join(site, "src/wrong.ts"));
    const failure = await command(site, tsc, ["-p", "."]).catch((error: unknown) =>
      isObject(error) ? String(error["stdout"]) : "",
    );
    expect(failure).toContain("Property 'titel' does not exist");
    expect(failure).toContain("Property 'heading' does not exist");
    expect(failure).toContain("Type 'string | null' is not assignable to type 'number | null'");
    expect(failure.match(/error TS/g)).toHaveLength(3);
  });
});

/** The code of the README. The first line of each block names its file. */
async function readmeFiles() {
  const readme = await readFile(join(root, "README.md"), "utf8");
  const blocks = readme.matchAll(/^```(?:ts|astro)\n(?:---\n)?\/\/ (src\/\S+)\n([\s\S]*?)^```$/gm);
  return [...blocks].map(([, name = "", code = ""]) => ({ name, code }));
}

/**
 * tsc cannot read .astro files, so this takes the frontmatter and puts it in a
 * function, where Astro can return a response.
 */
function frontmatter(code: string): string {
  const script = code.split("\n---\n")[0]!.replace("export const prerender = false;", "");
  const imports = script.match(/^import [\s\S]*?;$/gm) ?? [];
  const body = imports.reduce((rest, line) => rest.replace(line, ""), script);
  return [
    'import type { AstroGlobal } from "astro";',
    ...imports,
    `export async function page(Astro: AstroGlobal) {${body}}`,
  ].join("\n");
}

describe("README", () => {
  test("has code that passes the type check", { timeout: 30_000 }, async () => {
    const site = join(folder, "readme");
    await makeSite(site);
    await cp(join(root, "test/fixtures/site/astro.config.mjs"), join(site, "astro.config.mjs"));
    await cp(join(root, "test/fixtures/site/tsconfig.json"), join(site, "tsconfig.json"));
    const found = await readmeFiles();
    expect(found.length).toBeGreaterThan(10);
    for (const { name, code } of found) {
      const astroFile = name.endsWith(".astro");
      // "[slug]" is a part of a route, and tsc reads it as a pattern.
      const path = join(site, name.replaceAll(/[[\]]/g, "") + (astroFile ? ".ts" : ""));
      await mkdir(dirname(path), { recursive: true });
      await writeFile(path, astroFile ? frontmatter(code) : code);
    }
    await command(site, astro, ["sync"]);
    await expect(command(site, tsc, ["-p", "."])).resolves.toBe("");
  });
});
