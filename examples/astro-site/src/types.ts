// The types come from the server: "astro sync" or "astro dev" makes them.
import type { CmsyEntry, CmsyIncluded } from "@cmsy/astro";
import type { CollectionEntry } from "astro:content";

export type Article = CollectionEntry<"articles_en">["data"];
export type Author = CollectionEntry<"authors">["data"];

/** A live article has its author in full, because of "include". */
export type LiveArticle = CmsyEntry<
  Omit<Article, "author" | "published_at" | "updated_at" | "locale"> & {
    author: CmsyIncluded<Author> | null;
  }
>;
