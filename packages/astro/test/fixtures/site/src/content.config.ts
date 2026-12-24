import { cmsyLoader } from "@cmsy/astro";
import { defineCollection } from "astro:content";

const server = {
  url: import.meta.env.CMSY_URL,
  tenant: "bakery",
  token: import.meta.env.CMSY_TOKEN,
};

export const collections = {
  articles: defineCollection({
    loader: cmsyLoader({ ...server, type: "article", body: "content" }),
  }),
  authors: defineCollection({ loader: cmsyLoader({ ...server, type: "author" }) }),
  settings: defineCollection({ loader: cmsyLoader({ ...server, type: "settings" }) }),
};
