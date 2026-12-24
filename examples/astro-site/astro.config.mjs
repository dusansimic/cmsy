// @ts-check
import node from "@astrojs/node";
import { defineConfig, memoryCache } from "astro/config";

export default defineConfig({
  // The pages are static. A page with "prerender = false" is made for each request.
  adapter: node({ mode: "standalone" }),
  // The cache of the pages that are made for each request.
  cache: { provider: memoryCache() },
});
