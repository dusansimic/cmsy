import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { UploadError } from "@/gen/cmsy/v1/assets_pb";
import { bread, fakeUploads, fileOf } from "@/test/media";
import {
  busyLimitMs,
  claimUploads,
  createUploadStore,
  hasRunningUploads,
  uploadsOf,
} from "./upload-store";

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

/** Lets the answers of the requests reach the store. */
const settle = () => vi.advanceTimersByTimeAsync(0);

const names = (count: number) => Array.from({ length: count }, (_, i) => fileOf(`${i + 1}.jpg`));

const states = (store: ReturnType<typeof createUploadStore>) =>
  store.getState().uploads.map((upload) => upload.state);

// The server takes two uploads of one user at the same time.
test("runs two uploads at the same time", async () => {
  const sent = fakeUploads();
  const store = createUploadStore("bakery");

  store.add(names(4));
  expect(sent).toHaveLength(2);
  expect(states(store)).toEqual(["sending", "sending", "waiting", "waiting"]);
  expect(sent[0]!.url).toBe("/upload/bakery");

  sent[1]!.done(bread);
  await settle();
  expect(sent).toHaveLength(3);
  expect(sent[2]!.file.name).toBe("3.jpg");
  expect(states(store)).toEqual(["sending", "done", "sending", "waiting"]);
  expect(store.getState().uploads[1]!.asset?.fileName).toBe("bread.jpg");
  expect(store.getState().changes).toBe(1);
});

test("keeps the progress of each file", async () => {
  const sent = fakeUploads();
  const store = createUploadStore("bakery");

  store.add(names(2));
  sent[1]!.onProgress(400);
  expect(store.getState().uploads.map((upload) => upload.sent)).toEqual([0, 400]);
});

test("sends a new version to the address of the asset", () => {
  const sent = fakeUploads();

  createUploadStore("bakery").add(names(1), bread.id);
  expect(sent[0]!.url).toBe(`/upload/bakery/${bread.id}`);
});

test("cancel stops the request and starts the next one", async () => {
  const sent = fakeUploads();
  const store = createUploadStore("bakery");
  const [first, , third] = store.add(names(3));

  store.remove(third!);
  expect(sent).toHaveLength(2);
  store.add(names(1));
  store.remove(first!);
  await settle();

  expect(sent[0]!.signal.aborted).toBe(true);
  expect(sent).toHaveLength(3);
  expect(states(store)).toEqual(["sending", "sending"]);
  // The server can have the file already.
  expect(store.getState().changes).toBe(1);
});

describe("errors", () => {
  test.each([
    {
      name: "a reason",
      finish: "refuse",
      status: 413,
      error: UploadError.TOO_LARGE,
    },
    {
      name: "a proxy without an answer",
      finish: "page",
      status: 413,
      error: UploadError.TOO_LARGE,
    },
  ])("keeps $name", async ({ finish, status, error }) => {
    const sent = fakeUploads();
    const store = createUploadStore("bakery");

    store.add(names(1));
    if (finish === "refuse") {
      sent[0]!.refuse(status, error);
    } else {
      sent[0]!.answer(status, "<html>too large</html>");
    }
    await settle();

    expect(store.getState().uploads[0]).toMatchObject({
      state: "failed",
      problem: { kind: "upload", error, signedOut: false },
    });
  });

  test("no answer, and an answer that nobody can read", async () => {
    const sent = fakeUploads();
    const store = createUploadStore("bakery");

    store.add(names(2));
    sent[0]!.fail();
    sent[1]!.answer(500, "oops");
    await settle();

    expect(store.getState().uploads.map((upload) => upload.problem?.kind)).toEqual([
      "network",
      "general",
    ]);
  });

  test("no answer asks if the session ended", async () => {
    const sent = fakeUploads();
    const check = vi.fn<() => void>();
    const store = createUploadStore("bakery", check);

    store.add(names(1));
    sent[0]!.fail();
    await settle();

    expect(check).toHaveBeenCalledOnce();
  });

  test("a file over the limit of the server is not sent", () => {
    const sent = fakeUploads();
    const store = createUploadStore("bakery");
    const file = fileOf("big.jpg");
    store.setMaxBytes(file.size - 1);

    const [id] = store.add([file]);
    store.retry(id!);

    expect(sent).toHaveLength(0);
    expect(store.getState().uploads[0]).toMatchObject({
      state: "failed",
      problem: { kind: "upload", error: UploadError.TOO_LARGE, limit: file.size - 1 },
    });
    store.setMaxBytes(file.size);
    store.retry(id!);
    expect(sent).toHaveLength(1);
  });

  test("try again sends the file once more", async () => {
    const sent = fakeUploads();
    const store = createUploadStore("bakery");
    const [id] = store.add(names(1));

    sent[0]!.fail();
    await settle();
    store.retry(id!);
    expect(sent).toHaveLength(2);
    sent[1]!.done(bread);
    await settle();

    expect(states(store)).toEqual(["done"]);
    expect(store.getState().uploads[0]!.problem).toBeUndefined();
  });

  test("a busy server gets the file again, with growing pauses", async () => {
    const sent = fakeUploads();
    const store = createUploadStore("bakery");
    store.add(names(1));

    for (const pause of [2000, 4000, 8000, 16_000, 30_000, 30_000]) {
      sent.at(-1)!.refuse(503, UploadError.BUSY);
      await settle();
      expect(store.getState().uploads[0]).toMatchObject({ state: "waiting", busy: true });
      const count = sent.length;
      await vi.advanceTimersByTimeAsync(pause - 1);
      expect(sent).toHaveLength(count);
      await vi.advanceTimersByTimeAsync(1);
      expect(sent).toHaveLength(count + 1);
      expect(store.getState().uploads[0]).toMatchObject({ state: "sending", busy: false });
    }
    sent.at(-1)!.done(bread);
    await settle();
    expect(states(store)).toEqual(["done"]);
  });

  test("a server that stays busy for minutes ends the upload", async () => {
    const sent = fakeUploads();
    const store = createUploadStore("bakery");
    store.add(names(1));
    const start = Date.now();

    while (states(store)[0] !== "failed") {
      sent.at(-1)!.refuse(503, UploadError.BUSY);
      await vi.advanceTimersByTimeAsync(30_000);
    }
    expect(Date.now() - start).toBeGreaterThanOrEqual(busyLimitMs);
    expect(Date.now() - start).toBeLessThan(busyLimitMs + 2 * 60_000);
    expect(store.getState().uploads[0]!.problem).toMatchObject({ error: UploadError.BUSY });
    // Try again starts from the first pause.
    const count = sent.length;
    store.retry(store.getState().uploads[0]!.id);
    sent.at(-1)!.refuse(503, UploadError.BUSY);
    await vi.advanceTimersByTimeAsync(2000);
    expect(sent).toHaveLength(count + 2);
  });

  test("a busy file does not hold a place", async () => {
    const sent = fakeUploads();
    const store = createUploadStore("bakery");
    store.add(names(4));

    sent[0]!.refuse(503, UploadError.BUSY);
    await settle();
    expect(sent).toHaveLength(3);
    expect(states(store)).toEqual(["waiting", "sending", "sending", "waiting"]);
    // After its pause it waits for a free place.
    await vi.advanceTimersByTimeAsync(2000);
    expect(sent).toHaveLength(3);
    sent[1]!.done(bread);
    await settle();
    expect(sent[3]!.file.name).toBe("1.jpg");
  });

  test("cancel while it waits for a busy server sends nothing more", async () => {
    const sent = fakeUploads();
    const store = createUploadStore("bakery");
    const [id] = store.add(names(1));

    sent[0]!.refuse(503, UploadError.BUSY);
    await settle();
    store.remove(id!);
    await vi.advanceTimersByTimeAsync(60_000);

    expect(sent).toHaveLength(1);
  });

  test("an ended session stops the waiting files and tells once", async () => {
    const sent = fakeUploads();
    const signedOut = vi.fn<() => void>();
    const store = createUploadStore("bakery", signedOut);
    store.add(names(4));

    sent[0]!.refuse(401, UploadError.DENIED);
    await settle();

    expect(signedOut).toHaveBeenCalledOnce();
    expect(sent).toHaveLength(2);
    expect(states(store)).toEqual(["failed", "sending", "failed", "failed"]);
  });
});

test("another user does not get the list", () => {
  const sent = fakeUploads();
  claimUploads("mill", "anna", 0, () => {});
  uploadsOf("mill").add(names(1));

  claimUploads("mill", "anna", 0, () => {});
  expect(hasRunningUploads("mill")).toBe(true);
  claimUploads("mill", "boris", 0, () => {});
  expect(sent[0]!.signal.aborted).toBe(true);
  expect(uploadsOf("mill").getState().uploads).toEqual([]);
});
