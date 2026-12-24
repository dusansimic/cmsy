/**
 * Edits that could not be saved, for example because the session ended. They stay
 * in this browser tab, and come back when the same user opens the entry again.
 */
import type { Unsaved } from "./entry-store";

export interface UnsavedKey {
  tenant: string;
  user: string;
  type: string;
  /** Empty for a new entry and for the entry of a single type. */
  entry: string;
}

const prefix = (tenant: string, user: string) => `cmsy.unsaved:${tenant}:${user}:`;
const name = ({ tenant, user, type, entry }: UnsavedKey) =>
  `${prefix(tenant, user)}${type}:${entry}`;

/** The server values are kept only if they differ from the base values. */
type Kept = Omit<Unsaved, "server"> & { server?: Unsaved["server"] };

function write(key: UnsavedKey, unsaved: Unsaved): boolean {
  try {
    const { server, ...rest } = unsaved;
    // Blocks can be large, and the two are mostly the same.
    const kept: Kept =
      JSON.stringify(server) === JSON.stringify(unsaved.base) ? rest : { ...rest, server };
    sessionStorage.setItem(name(key), JSON.stringify(kept));
    return true;
  } catch {
    // The storage is full or turned off.
    return false;
  }
}

export function keepUnsaved(key: UnsavedKey, unsaved: Unsaved): boolean {
  // Without the lost saves, the edits of a large entry can still fit.
  return write(key, unsaved) || write(key, { ...unsaved, lost: [] });
}

export function readUnsaved(key: UnsavedKey): Unsaved | undefined {
  try {
    const text = sessionStorage.getItem(name(key));
    const kept: Kept | undefined = text ? JSON.parse(text) : undefined;
    return kept && { ...kept, server: kept.server ?? kept.base };
  } catch {
    return undefined;
  }
}

export function dropUnsaved(key: UnsavedKey) {
  try {
    sessionStorage.removeItem(name(key));
  } catch {
    // The storage is turned off, so there is nothing to remove.
  }
}

/** The form on the screen, so that sign out knows about its edits. */
export interface OpenForm {
  /** Saves now. Gives false if edits stay unsaved. */
  save: () => Promise<boolean>;
  /** Forgets the edits, so that they are not kept. */
  discard: () => void;
}

let openForm: OpenForm | undefined;

/** Returns the function that removes the form again. */
export function setOpenForm(form: OpenForm) {
  openForm = form;
  return () => {
    if (openForm === form) {
      openForm = undefined;
    }
  };
}

function keptNames(tenant: string, user: string): string[] {
  try {
    return Object.keys(sessionStorage).filter((key) => key.startsWith(prefix(tenant, user)));
  } catch {
    return [];
  }
}

/** Saves the open form. Gives false if the user has edits that are not saved. */
export async function saveEdits(tenant: string, user: string): Promise<boolean> {
  const saved = openForm ? await openForm.save() : true;
  return saved && keptNames(tenant, user).length === 0;
}

/** Removes all edits of the user that are not saved. */
export function dropEdits(tenant: string, user: string) {
  openForm?.discard();
  for (const key of keptNames(tenant, user)) {
    sessionStorage.removeItem(key);
  }
}
