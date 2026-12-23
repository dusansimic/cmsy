import { create } from "zustand";

const visibleMs = 8000;
let timer: ReturnType<typeof setTimeout> | undefined;

interface NoticeState {
  message: string;
  /** Changes with each message, so that the same text is announced again. */
  id: number;
  show: (message: string) => void;
  clear: () => void;
}

export const useNoticeStore = create<NoticeState>()((set, get) => ({
  message: "",
  id: 0,
  show: (message) => {
    clearTimeout(timer);
    timer = setTimeout(() => get().clear(), visibleMs);
    set((state) => ({ message, id: state.id + 1 }));
  },
  clear: () => {
    clearTimeout(timer);
    set({ message: "" });
  },
}));
