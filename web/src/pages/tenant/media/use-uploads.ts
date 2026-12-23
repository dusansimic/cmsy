import { useEffect, useRef } from "react";
import { useStore } from "zustand";
import { useScope } from "@/api/scope-context";
import { uploadsOf } from "./upload-store";

/** The uploads of the tenant of the page. */
export function useUploads() {
  const { tenant = "" } = useScope();
  const store = uploadsOf(tenant);
  const uploads = useStore(store, (state) => state.uploads);
  const changes = useStore(store, (state) => state.changes);
  return { store, uploads, changes };
}

/** Runs the callback after an upload that can have changed the library. */
export function useLibraryChanged(callback: () => unknown) {
  const { changes } = useUploads();
  const seen = useRef(changes);

  useEffect(() => {
    if (seen.current !== changes) {
      seen.current = changes;
      void callback();
    }
  }, [changes, callback]);
}
