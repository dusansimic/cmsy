import { getCollection } from "astro:content";

export async function read() {
  for (const { data } of await getCollection("articles")) {
    console.log(data.titel);
    for (const block of data.sections) {
      if (block.type === "quote") console.log(block.data.heading);
    }
    const views: number | null = data.views;
    console.log(views);
  }
}
