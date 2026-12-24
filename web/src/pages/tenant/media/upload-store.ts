/**
 * The uploads of one tenant. They go on when the user opens another page of the
 * app. This file has no React code.
 */
import { fromJson, type JsonValue } from "@bufbuild/protobuf";
import { createStore } from "zustand/vanilla";
import { UploadAnswerSchema, UploadError } from "@/gen/cmsy/v1/assets_pb";
import type { Asset } from "@/gen/cmsy/v1/media_pb";
import { uploadRequest } from "./upload-request";

/** The server takes at most this many uploads of one user at the same time. */
export const uploadsAtOnce = 2;
/**
 * If the server is busy, an upload waits and starts again by itself. The pauses
 * grow from the first one to the longest one, and end after busyLimitMs.
 */
const firstPauseMs = 2000;
const longestPauseMs = 30_000;
export const busyLimitMs = 5 * 60_000;

/**
 * "network" means that there is no answer, "general" an answer without a reason.
 * limit is the largest size in bytes, if the app refused the file itself.
 */
export type Problem =
  | { kind: "upload"; error: UploadError; signedOut: boolean; limit?: number }
  | { kind: "network" | "general" };

export interface Upload {
  id: number;
  file: File;
  /** Set if the file is a new version of this asset. */
  assetId: string | undefined;
  state: "waiting" | "sending" | "done" | "failed";
  /** Set while a waiting upload has a pause, because the server was busy. */
  busy: boolean;
  /** In bytes. */
  sent: number;
  problem: Problem | undefined;
  /** Set when the upload is done. */
  asset: Asset | undefined;
}

export interface UploadState {
  uploads: Upload[];
  /** Goes up when the library on the server can have changed. */
  changes: number;
}

let lastId = 0;

interface Busy {
  /** When the pauses end. */
  until: number;
  /** The length of the next pause. */
  next: number;
  /** Set during a pause. */
  timer: ReturnType<typeof setTimeout> | undefined;
}

function read(status: number, body: string): Asset | Problem {
  const signedOut = status === 401;
  try {
    const json: JsonValue = JSON.parse(body);
    const answer = fromJson(UploadAnswerSchema, json, {
      ignoreUnknownFields: true,
    });
    if (status < 300 && answer.asset) {
      return answer.asset;
    }
    if (answer.error !== UploadError.UNSPECIFIED) {
      return { kind: "upload", error: answer.error, signedOut };
    }
  } catch {
    // For example a proxy that answers with a page.
  }
  // A proxy can have its own limit.
  const error = signedOut
    ? UploadError.DENIED
    : status === 413
      ? UploadError.TOO_LARGE
      : status === 503
        ? UploadError.BUSY
        : undefined;
  return error === undefined ? { kind: "general" } : { kind: "upload", error, signedOut };
}

const isProblem = (result: Asset | Problem): result is Problem => !("$typeName" in result);

/**
 * checkSession runs if an upload finds that the session ended, or if it gets no
 * answer: some browsers lose the answer of a refused upload.
 */
export function createUploadStore(tenant: string, checkSession: () => void = () => {}) {
  const store = createStore<UploadState>()(() => ({ uploads: [], changes: 0 }));
  const running = new Map<number, AbortController>();
  // The uploads that found the server busy.
  const busy = new Map<number, Busy>();
  // The largest size of a file in bytes. 0 means that it is not known.
  let maxBytes = 0;

  const patch = (id: number, values: Partial<Upload>, changed = false) =>
    store.setState(({ uploads, changes }) => ({
      uploads: uploads.map((upload) => (upload.id === id ? { ...upload, ...values } : upload)),
      changes: changed ? changes + 1 : changes,
    }));

  const attempt = async (upload: Upload, signal: AbortSignal): Promise<Asset | Problem> => {
    const path = `/upload/${encodeURIComponent(tenant)}`;
    try {
      const { status, body } = await uploadRequest.send({
        url: upload.assetId ? `${path}/${upload.assetId}` : path,
        file: upload.file,
        signal,
        onProgress: (sent) => {
          if (!signal.aborted) {
            patch(upload.id, { sent });
          }
        },
      });
      return read(status, body);
    } catch {
      return { kind: "network" };
    }
  };

  /** Gives false if the upload waited long enough for the busy server. */
  const pause = (id: number) => {
    const found = busy.get(id) ?? {
      until: Date.now() + busyLimitMs,
      next: firstPauseMs,
      timer: undefined,
    };
    if (Date.now() >= found.until) {
      return false;
    }
    busy.set(id, found);
    found.timer = setTimeout(() => {
      found.timer = undefined;
      patch(id, { busy: false });
      pump();
    }, found.next);
    found.next = Math.min(2 * found.next, longestPauseMs);
    patch(id, { state: "waiting", busy: true, sent: 0 });
    return true;
  };

  const forget = (id: number) => {
    clearTimeout(busy.get(id)?.timer);
    busy.delete(id);
  };

  const run = async (upload: Upload, controller: AbortController) => {
    const { signal } = controller;
    const result = await attempt(upload, signal);
    // A canceled upload is not in the list any more.
    if (signal.aborted) {
      return;
    }
    running.delete(upload.id);
    const serverBusy =
      isProblem(result) && result.kind === "upload" && result.error === UploadError.BUSY;
    // The place is free for the other uploads during the pause.
    if (serverBusy && pause(upload.id)) {
      pump();
      return;
    }
    forget(upload.id);
    if (!isProblem(result)) {
      patch(upload.id, { state: "done", sent: upload.file.size, asset: result }, true);
    } else {
      patch(upload.id, { state: "failed", problem: result });
      if (result.kind === "upload" && result.signedOut) {
        // The other files would get the same answer, or go to another account.
        [...busy.keys()].forEach(forget);
        store.setState(({ uploads }) => ({
          uploads: uploads.map((item) =>
            item.state === "waiting"
              ? { ...item, state: "failed", busy: false, problem: result }
              : item,
          ),
        }));
      }
      if (result.kind === "network" || (result.kind === "upload" && result.signedOut)) {
        checkSession();
      }
    }
    pump();
  };

  const pump = () => {
    // A file that the server refuses for its size is not sent.
    if (maxBytes > 0) {
      for (const { id, file, state } of store.getState().uploads) {
        if (state === "waiting" && file.size > maxBytes) {
          const error = UploadError.TOO_LARGE;
          const problem = { kind: "upload", error, signedOut: false, limit: maxBytes } as const;
          patch(id, { state: "failed", problem });
        }
      }
    }
    const waiting = store
      .getState()
      .uploads.filter((upload) => upload.state === "waiting" && !upload.busy);
    for (const upload of waiting.slice(0, uploadsAtOnce - running.size)) {
      const controller = new AbortController();
      running.set(upload.id, controller);
      patch(upload.id, { state: "sending", sent: 0 });
      void run(upload, controller);
    }
  };

  const stop = (id: number) => {
    running.get(id)?.abort();
    return running.delete(id);
  };

  return {
    subscribe: store.subscribe,
    getState: store.getState,
    getInitialState: store.getInitialState,

    /** The largest size of a file in bytes, from the server. */
    setMaxBytes(bytes: number) {
      maxBytes = bytes;
    },

    /** Gives the IDs of the new uploads. */
    add(files: File[], assetId?: string): number[] {
      const added = files.map((file): Upload => ({
        id: ++lastId,
        file,
        assetId,
        state: "waiting",
        busy: false,
        sent: 0,
        problem: undefined,
        asset: undefined,
      }));
      store.setState(({ uploads }) => ({ uploads: [...uploads, ...added] }));
      pump();
      return added.map((upload) => upload.id);
    },

    /** Removes an upload from the list, and stops it if it runs. */
    remove(id: number) {
      // The server can have the file already.
      const changed = stop(id);
      forget(id);
      store.setState(({ uploads, changes }) => ({
        uploads: uploads.filter((upload) => upload.id !== id),
        changes: changed ? changes + 1 : changes,
      }));
      pump();
    },

    retry(id: number) {
      forget(id);
      patch(id, { state: "waiting", busy: false, problem: undefined, sent: 0 });
      pump();
    },

    clearDone() {
      store.setState(({ uploads }) => ({
        uploads: uploads.filter((upload) => upload.state !== "done"),
      }));
    },

    /** Stops all uploads and empties the list. */
    reset() {
      [...running.keys()].forEach(stop);
      [...busy.keys()].forEach(forget);
      store.setState({ uploads: [] });
    },
  };
}

export type UploadStore = ReturnType<typeof createUploadStore>;

export const isRunning = (upload: Upload) =>
  upload.state === "waiting" || upload.state === "sending";

interface Entry {
  store: UploadStore;
  /** The user who added the files. */
  owner: string;
  checkSession: () => void;
}

const tenants = new Map<string, Entry>();

const entryOf = (tenant: string): Entry => {
  let entry = tenants.get(tenant);
  if (!entry) {
    const created: Entry = {
      store: createUploadStore(tenant, () => created.checkSession()),
      owner: "",
      checkSession: () => {},
    };
    entry = created;
    tenants.set(tenant, entry);
  }
  return entry;
};

export const uploadsOf = (tenant: string): UploadStore => entryOf(tenant).store;

export const hasRunningUploads = (tenant: string) =>
  tenants.get(tenant)?.store.getState().uploads.some(isRunning) ?? false;

/** Stops and forgets the uploads of a tenant, such as at sign out. */
export function dropUploads(tenant: string) {
  tenants.get(tenant)?.store.reset();
}

/**
 * Tells who uses the tenant now, and the largest size of a file. The list of
 * another user is dropped. For checkSession see createUploadStore.
 */
export function claimUploads(
  tenant: string,
  user: string,
  maxBytes: number,
  checkSession: () => void,
) {
  const entry = entryOf(tenant);
  if (entry.owner && entry.owner !== user) {
    entry.store.reset();
  }
  entry.owner = user;
  entry.store.setMaxBytes(maxBytes);
  entry.checkSession = checkSession;
}

// A reload or a closed tab stops the uploads, so the browser asks first.
globalThis.addEventListener?.("beforeunload", (event) => {
  if ([...tenants.keys()].some(hasRunningUploads)) {
    event.preventDefault();
  }
});
