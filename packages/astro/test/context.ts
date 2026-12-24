/** The parts of the context of Astro that a loader uses. The store works like that of Astro. */
import type { Loader, LoaderContext } from "astro/loaders";
import { z } from "astro/zod";

interface Stored {
  id: string;
  data: Record<string, unknown>;
  digest?: string | number;
  rendered?: { html: string };
}

const unchanged = async (data: unknown) => data;

export function testContext() {
  const entries = new Map<string, Stored>();
  const meta = new Map<string, string>();
  const lines: string[] = [];
  const warnings: string[] = [];
  let parse: (data: unknown) => Promise<unknown> = unchanged;
  const context = {
    collection: "articles",
    store: {
      keys: () => [...entries.keys()],
      has: (key: string) => entries.has(key),
      delete: (key: string) => entries.delete(key),
      set: (item: Stored) => {
        if (item.digest && entries.get(item.id)?.digest === item.digest) return false;
        entries.set(item.id, item);
        return true;
      },
    },
    meta,
    logger: {
      info: (line: string) => lines.push(line),
      warn: (line: string) => warnings.push(line),
    },
    parseData: ({ data }: { data: unknown }) => parse(data),
    generateDigest: (text: string) => text,
  };

  return {
    entries,
    meta,
    lines,
    warnings,
    /** Runs the loader like a sync of Astro: with the schema of createSchema. */
    async load(loader: Loader, options: { schema?: boolean; between?: () => void } = {}) {
      if (options.schema !== false && "createSchema" in loader && loader.createSchema) {
        const { schema } = await loader.createSchema();
        parse = (data) => z.parseAsync(schema, data);
      }
      // A change of the server after the schema was read.
      options.between?.();
      // The fake has only the parts that the loader uses.
      // oxlint-disable-next-line typescript/no-unsafe-type-assertion
      await loader.load(context as unknown as LoaderContext);
    },
  };
}
