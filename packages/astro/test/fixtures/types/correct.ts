import { getCollection } from "astro:content";

export async function read() {
  for (const { data } of await getCollection("articles")) {
    const title: string | null = data.title;
    const color: "red" | 'gr"een' | (string & {}) | null = data.color;
    const tags: string[] = data.tags;
    const author: string | undefined = data.author?.type;
    const width: number | null | undefined = data.cover?.width;
    for (const block of data.sections) {
      // The union narrows by the type of the block.
      if (block.type === "hero") {
        const heading: string | null | undefined = block.data.heading;
        const link: string | undefined = block.data.link?.id;
        console.log(heading, link, block.data.inner?.[0]?.data.text);
      } else {
        const text: string | null | undefined = block.data.text;
        console.log(text);
      }
    }
    console.log(title, color, tags, author, width, data.published_at.length);
  }
}
