/** Dragging with real pointer events. */
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { type Locator, userEvent } from "vitest/browser";
import { openPage, stored, typeIds } from "@/test/blocks";
import { asBlocks } from "./blocks";

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true, toFake: ["setTimeout", "clearTimeout"] });
  sessionStorage.clear();
});
afterEach(() => {
  vi.useRealTimers();
});

const pause = () => vi.advanceTimersByTimeAsync(1600);

const three = [
  stored("a", typeIds.hero, { heading: "One" }),
  stored("b", typeIds.hero, { heading: "Two" }),
  stored("s", typeIds.section, {
    title: "Three",
    cards: [stored("c1", typeIds.card, { name: "Rye" }), stored("c2", typeIds.card)],
  }),
];

/** The handle of the card whose head has the name. */
function handle(head: Locator) {
  return head.element().closest("li")!.querySelector('[data-testid="drag-handle"]')!;
}

/** Sends an event of the browser's drag and drop to the middle of a part of an element. */
function drag(type: string, target: Element, dataTransfer: DataTransfer, part = 0.5) {
  const box = target.getBoundingClientRect();
  target.dispatchEvent(
    new DragEvent(type, {
      bubbles: true,
      cancelable: true,
      dataTransfer,
      clientX: box.left + box.width / 2,
      clientY: box.top + box.height * part,
    }),
  );
}

const line = () => document.querySelector<HTMLElement>('[data-testid="drop-line"]');

/** The upper or the lower half of the head of a card. */
const half = (head: Locator, side: "top" | "bottom") => ({
  x: 20,
  y: side === "top" ? 2 : head.element().getBoundingClientRect().height - 2,
});

test("drags a block to another place of its list", async () => {
  const { screen, saved } = openPage(three);
  const page = await screen;
  const one = page.getByRole("button", { name: /^Hero One/ });
  const two = page.getByRole("button", { name: /^Hero Two/ });
  await expect.element(one).toBeVisible();
  await userEvent.dragAndDrop(handle(one), two, {
    targetPosition: half(two, "bottom"),
    steps: 10,
  });
  await pause();

  await expect.poll(() => saved().map((block) => block.id)).toEqual(["b", "a", "s"]);
  await expect.element(page.getByText("Hero “One” moved to position 2 of 3.")).toBeInTheDocument();
  expect(line()).toBeNull();

  const third = page.getByRole("button", { name: /^Section Three/ });
  await userEvent.dragAndDrop(handle(third), two, { targetPosition: half(two, "top") });
  await pause();

  await expect.poll(() => saved().map((block) => block.id)).toEqual(["s", "b", "a"]);
});

// Events that the test sends: a real pointer can drop before a frame shows the line.
test("shows a line where the block goes", async () => {
  const { screen, saved } = openPage(three);
  const page = await screen;
  const one = page.getByRole("button", { name: /^Hero One/ });
  const two = page.getByRole("button", { name: /^Hero Two/ });
  await expect.element(two).toBeVisible();
  const source = handle(one);
  const target = two.element();
  const data = new DataTransfer();

  drag("dragstart", source, data);
  await new Promise(requestAnimationFrame);
  drag("dragenter", target, data, 0.9);
  drag("dragover", target, data, 0.9);
  await expect.poll(() => line()?.dataset.edge).toBe("bottom");

  drag("dragover", target, data, 0.1);
  await expect.poll(() => line()?.dataset.edge).toBe("top");

  drag("dragend", source, data);
  await expect.poll(line).toBeNull();
  expect(saved().map((block) => block.id)).toEqual(["a", "b", "s"]);
});

test("drags only inside the same list", async () => {
  const { screen, saved } = openPage(three);
  const page = await screen;
  await page.getByRole("button", { name: /^Section Three/ }).click();
  const one = page.getByRole("button", { name: /^Hero One/ });
  const rye = page.getByRole("button", { name: /^Card Rye/ });
  const second = page.getByRole("button", { name: /^Card$/ });
  const cards = () =>
    asBlocks(saved().find((block) => block.id === "s")!.data.cards).map((item) => item.id);

  await userEvent.dragAndDrop(handle(second), rye, { targetPosition: half(rye, "top") });
  await pause();
  await expect.poll(cards).toEqual(["c2", "c1"]);

  // A block of the page does not go into a block: it goes next to it.
  await userEvent.dragAndDrop(handle(one), rye, { targetPosition: half(rye, "top") });
  await pause();
  await expect.poll(() => saved().map((block) => block.id)).toEqual(["b", "s", "a"]);
  expect(cards()).toEqual(["c2", "c1"]);
});

test("dragging text in an editor moves no block", async () => {
  const { screen, saved, server } = openPage(three);
  const page = await screen;
  await page.getByRole("button", { name: /^Hero One/ }).click();
  const editor = page.getByRole("textbox", { name: "Text" });
  await editor.click();
  await userEvent.keyboard("bread");
  await pause();
  server.saved.mockClear();
  const two = page.getByRole("button", { name: /^Hero Two/ });

  await userEvent.dragAndDrop(editor, two, { targetPosition: half(two, "bottom") });
  await pause();

  expect(saved().map((block) => block.id)).toEqual(["a", "b", "s"]);
  await expect.element(editor).toHaveTextContent("bread");
});
