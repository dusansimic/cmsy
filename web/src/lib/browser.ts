/** Calls of the browser that leave the app. Tests replace them. */
export const browser = {
  /** Opens an address that the server gave, in this window. */
  assign: (url: string) => {
    if (isWebAddress(url)) {
      window.location.assign(url);
    }
  },
  /** Opens an empty window. The browser allows it only directly after a click. */
  openWindow: (): { location: { replace: (url: string) => void }; close: () => void } | null => {
    const opened = window.open("", "_blank");
    if (opened) {
      // The page of the provider must not reach this window.
      opened.opener = null;
    }
    return opened;
  },
};

export function isWebAddress(url: string): boolean {
  const protocol = URL.parse(url, window.location.origin)?.protocol;
  return protocol === "https:" || protocol === "http:";
}
