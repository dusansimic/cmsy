// Writes the licence texts of the npm packages that are in the web bundle.
import { existsSync, readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import type { Plugin } from "vite";

const web = fileURLToPath(new URL("..", import.meta.url));

// These packages have no licence file. They are Apache-2.0, and the source file
// here starts with the notice of their other licence, if they have one.
const withoutLicenceFile: Record<string, string | null> = {
  "@bufbuild/protobuf": "dist/esm/wire/varint.js",
  "@connectrpc/connect": null,
  "@connectrpc/connect-query": null,
  "@connectrpc/connect-query-core": null,
  "@connectrpc/connect-web": null,
};

/**
 * The folders of the packages that the CSS files import. Tailwind reads these
 * imports itself, so Vite does not see them as modules.
 */
export function cssPackageDirs(): string[] {
  const src = join(web, "src");
  const names = readdirSync(src, { recursive: true, encoding: "utf8" })
    .filter((file) => file.endsWith(".css"))
    .flatMap((file) => [
      ...readFileSync(join(src, file), "utf8").matchAll(
        /^@import\s+["']((?:@[\w.-]+\/)?\w[\w.-]*)/gm,
      ),
    ])
    .map((match) => match[1]!);
  return [...new Set(names)].map((name) => join(web, "node_modules", name));
}

interface Manifest {
  name: string;
  version: string;
  license: string;
}

export function readManifest(dir: string): Manifest {
  const manifest: Manifest = JSON.parse(readFileSync(join(dir, "package.json"), "utf8"));
  return manifest;
}

function licenceText(dir: string): string {
  const { name, version, license } = readManifest(dir);
  const texts = readdirSync(dir)
    .filter((file) => /^(licen[cs]e|copying|notice)/i.test(file))
    .toSorted()
    .map((file) => readFileSync(join(dir, file), "utf8").trim());

  if (texts.length === 0) {
    const source = withoutLicenceFile[name];
    if (source === undefined) {
      throw new Error(`No licence file in ${name}. Add the package to web/licenses/plugin.ts.`);
    }
    if (source) {
      // The comment lines at the start of the file.
      texts.push(/^(\/\/.*\n)+/.exec(readFileSync(join(dir, source), "utf8"))![0].trim());
    }
    texts.push(readFileSync(join(web, "licenses", "Apache-2.0.txt"), "utf8").trim());
  }
  return `==== ${name} ${version}, ${license} ====\n\n${texts.join("\n\n")}\n`;
}

export function thirdPartyLicenses(fileName: string): Plugin {
  return {
    name: "cmsy:third-party-licenses",
    apply: "build",
    generateBundle(_, bundle) {
      const dirs = new Set(cssPackageDirs().filter((dir) => existsSync(dir)));
      for (const chunk of Object.values(bundle)) {
        for (const id of chunk.type === "chunk" ? chunk.moduleIds : []) {
          // The last node_modules part of the path gives the package folder.
          const match = /^[^\0].*\/node_modules\/(@[^/]+\/)?[^/]+/.exec(id);
          if (match) {
            dirs.add(match[0]);
          }
        }
      }
      const source = [...dirs].map(licenceText).toSorted().join("\n");
      this.emitFile({ type: "asset", fileName, source });
    },
  };
}
