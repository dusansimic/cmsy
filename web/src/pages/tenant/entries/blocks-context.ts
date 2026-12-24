/**
 * What all blocks of an entry form use. The form provides it, so that a card
 * gets only what belongs to its block.
 */
import { createContext } from "react";
import { createStore } from "zustand/vanilla";
import type { ContentType } from "@/gen/cmsy/v1/schema_pb";
import type { UploadStore } from "../media/upload-store";
import type { EntryStore } from "./entry-store";

/** The open blocks, by "locale/block ID". Stored blocks are closed at first. */
export const createBlocksUi = () =>
  createStore<{ open: ReadonlySet<string> }>()(() => ({ open: new Set<string>() }));

export type BlocksUi = ReturnType<typeof createBlocksUi>;

export const openKey = (locale: string, id: string) => `${locale}/${id}`;

export function setOpen(ui: BlocksUi, keys: string[], open: boolean) {
  const next = new Set(ui.getState().open);
  for (const key of keys) {
    if (open) {
      next.add(key);
    } else {
      next.delete(key);
    }
  }
  ui.setState({ open: next });
}

export const BlocksFormContext = createContext<{
  store: EntryStore;
  uploads: UploadStore;
  ui: BlocksUi;
  types: ContentType[];
  /** The language on the screen, for fields that are not translated. */
  tab: { code: string; name: string };
} | null>(null);
