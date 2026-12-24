/** A long page: typing in one block must not draw the other blocks again. */
import { expect, test, vi } from "vitest";
import { openPage, stored, typeIds } from "@/test/blocks";
import * as blocks from "./blocks";

// A card calls blockTitle each time it is drawn, so the calls count the cards.
vi.mock(import("./blocks"), { spy: true });

const long = Array.from({ length: 200 }, (_, i) =>
  stored(`b${i}`, typeIds.hero, {
    heading: `Heading ${i}`,
    text: {
      type: "doc",
      content: [{ type: "paragraph", content: [{ type: "text", text: "Some text. ".repeat(20) }] }],
    },
  }),
);

/** Types one character as React sees it, and gives the time until the page is ready. */
const heads = () => document.querySelectorAll<HTMLButtonElement>("[data-focus^='toggle/']");

async function press(input: HTMLInputElement) {
  const start = performance.now();
  // The setter of the element, without the one that React added to watch it.
  Reflect.set(HTMLInputElement.prototype, "value", `${input.value}x`, input);
  input.dispatchEvent(new Event("input", { bubbles: true }));
  await Promise.resolve();
  // The layout belongs to the time of the key press.
  document.body.getBoundingClientRect();
  return performance.now() - start;
}

test.each([0, 20])(
  "draws only one block of 200 with %i more open",
  { timeout: 60_000 },
  async (more) => {
    const { screen } = openPage(long);
    const page = await screen;
    await expect.poll(() => heads().length, { timeout: 30_000 }).toBe(200);
    for (let i = 0; i <= more; i++) {
      heads()[i]!.click();
    }
    await expect
      .poll(() => document.querySelectorAll(".tiptap").length, { timeout: 30_000 })
      .toBe(more + 1);
    const input = page
      .getByRole("textbox", { name: /Heading/ })
      .first()
      .element();
    if (!(input instanceof HTMLInputElement)) {
      throw new Error("the heading is not an input");
    }
    await press(input);
    vi.mocked(blocks.blockTitle).mockClear();

    const times: number[] = [];
    for (let i = 0; i < 20; i++) {
      times.push(await press(input));
    }

    // Its title and its name, in each of the 20 key presses.
    expect(vi.mocked(blocks.blockTitle).mock.calls.length).toBeLessThanOrEqual(40);
    const drawn = new Set(vi.mocked(blocks.blockTitle).mock.calls.map(([block]) => block.id));
    expect([...drawn]).toEqual(["b0"]);
    times.sort((a, b) => a - b);
    console.log(
      `key press with ${more + 1} open of 200: median ${times[10]!.toFixed(1)} ms, ` +
        `worst ${times.at(-1)!.toFixed(1)} ms`,
    );
  },
);
