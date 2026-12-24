/** The app with a server of one entry that is only in memory. */
import { Code, ConnectError, type ServiceImpl } from "@connectrpc/connect";
import { vi } from "vitest";
import type { AssetService } from "@/gen/cmsy/v1/assets_pb";
import {
  type CreateEntryRequest,
  type Entry,
  type EntryService,
  type SaveEntryRequest,
} from "@/gen/cmsy/v1/entries_pb";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { Role } from "@/gen/cmsy/v1/types_pb";
import { type Changes, toDraft, toVersion } from "@/pages/tenant/entries/values";
import { member } from "./content";
import {
  article,
  type EntryInit,
  entryError,
  entryOf,
  everything,
  ids,
  locales,
  person,
  savedDraft,
  settings,
  summary,
} from "./entries";
import { renderApp } from "./render";

type Services = Partial<ServiceImpl<typeof EntryService>>;
type Assets = Partial<ServiceImpl<typeof AssetService>>;

const changesOf = (request: SaveEntryRequest): Changes => ({
  shared: request.changes?.shared ?? {},
  locales: Object.fromEntries(
    (request.changes?.locales ?? []).map(({ locale, values }) => [locale, values ?? {}]),
  ),
  removed: request.removeLocales,
});

/** Keeps one entry. It keeps the rest of the entry in each change. */
export function memory(start?: EntryInit) {
  let current: Entry | undefined = start && entryOf(start);
  let init: EntryInit = start ?? {};
  const set = (next: EntryInit) => {
    init = { ...init, ...next };
    current = entryOf(init);
    return current;
  };
  const saved = vi.fn<(request: SaveEntryRequest) => void>();
  const created = vi.fn<(request: CreateEntryRequest) => void>();
  const services = {
    getEntry: () => {
      if (!current) {
        throw new ConnectError("no entry", Code.NotFound);
      }
      return { entry: current };
    },
    createEntry: (request) => {
      created(request);
      const draft = toDraft({
        shared: request.values?.shared,
        locales: request.values?.locales ?? [],
      });
      return { entry: set({ typeId: request.typeId, revision: 1n, draft: toVersion(draft) }) };
    },
    saveEntry: (request) => {
      saved(request);
      if (request.revision !== current!.revision) {
        throw entryError(ErrorReason.ENTRY_CHANGED);
      }
      const draft = savedDraft(toDraft(current!.draft), changesOf(request));
      return { entry: set({ revision: request.revision + 1n, draft: toVersion(draft) }) };
    },
    getReviewCounts: () => ({ ready: 0n, sentBack: 0n }),
    listEntries: () => ({
      entries: [summary(ids.anna, "Anna Writer"), summary(ids.boris, "Boris Editor")],
    }),
  } satisfies Services;
  return {
    services,
    saved,
    created,
    set,
    current: () => current!,
    draft: () => toDraft(current!.draft),
  };
}

export const types = [article, person, settings, everything];

export function openApp(
  path: string,
  entries: Services,
  role: Role = Role.EDITOR,
  list = types,
  assets: Assets = {},
) {
  const base = member(role, path);
  return renderApp({
    ...base,
    assets,
    auth: { ...base.auth, logout: () => ({}) },
    schema: {
      listContentTypes: () => ({ types: list, maxTypes: 30, maxFields: 100, maxBlockTypes: 50 }),
    },
    locales: { listLocales: () => ({ locales }) },
    entries,
  });
}
