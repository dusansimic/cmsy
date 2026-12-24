// The content that the build reads. Each language has its own collection.
import { cmsyLoader } from "@cmsy/astro";
import { defineCollection } from "astro:content";
import { server } from "./cmsy";

const articles = (locale: string) =>
  defineCollection({
    loader: cmsyLoader({ ...server, type: "article", locale, body: "content" }),
  });

const settings = (locale: string) =>
  defineCollection({ loader: cmsyLoader({ ...server, type: "settings", locale }) });

export const collections = {
  articles_en: articles("en"),
  articles_sr: articles("sr"),
  settings_en: settings("en"),
  settings_sr: settings("sr"),
  authors: defineCollection({ loader: cmsyLoader({ ...server, type: "author" }) }),
};
