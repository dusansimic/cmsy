/** Helpers for random runs of a store with fake timers. */
import { Code, ConnectError } from "@connectrpc/connect";
import { vi } from "vitest";

/** A small random generator (mulberry32). */
export function generator(seed: number) {
  let state = seed;
  const next = () => {
    state = (state + 0x6d2b79f5) | 0;
    let t = Math.imul(state ^ (state >>> 15), 1 | state);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
  return {
    chance: (part: number) => next() < part,
    below: (count: number) => Math.floor(next() * count),
    pick: <T>(items: readonly T[]) => items[Math.floor(next() * items.length)]!,
  };
}

/** Waits for a request, with the timers of its retries. */
export async function settle(request: Promise<unknown>) {
  const state = { done: false };
  const ended = request.finally(() => {
    state.done = true;
  });
  while (!state.done) {
    await vi.advanceTimersByTimeAsync(1000);
  }
  await ended;
}

export const lost = () => new ConnectError("lost", Code.DeadlineExceeded);
