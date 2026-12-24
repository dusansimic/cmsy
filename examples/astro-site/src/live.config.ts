// The content that a page reads for each request.
import { cmsyLiveLoader } from "@cmsy/astro";
import { defineLiveCollection } from "astro:content";
import { getSecret } from "astro:env/server";
import { server } from "./cmsy";
import type { LiveArticle } from "./types";

const options = (locale: string) => ({
  ...server,
  type: "article",
  locale,
  body: "content",
  // The answer has the full author, not only its ID.
  include: ["author"],
});

const published = (locale: string) =>
  defineLiveCollection({ loader: cmsyLiveLoader<LiveArticle>(options(locale)) });

const drafts = (locale: string) =>
  defineLiveCollection({
    loader: cmsyLiveLoader<LiveArticle>({
      ...options(locale),
      token: getSecret("CMSY_PREVIEW_TOKEN"),
      status: "draft",
    }),
  });

export const collections = {
  liveArticles_en: published("en"),
  liveArticles_sr: published("sr"),
  previewArticles_en: drafts("en"),
  previewArticles_sr: drafts("sr"),
};
