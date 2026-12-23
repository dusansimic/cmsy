export const en = {
  appName: "cmsy",
  skipToContent: "Skip to main content",
  footer: {
    licence: "Open source under the BSD 2-Clause licence.",
    source: "Source code",
  },
  theme: {
    label: "Color theme",
    system: "System theme",
    light: "Light theme",
    dark: "Dark theme",
  },
  start: {
    title: "Welcome to cmsy",
    lead: "A self-hosted headless CMS for Astro sites.",
    server: "Server",
    version: "Version",
    loading: "Loading server information",
    errorTitle: "Cannot read the server information",
    errorText: "Make sure that the server runs, then try again.",
    retry: "Try again",
  },
  notFound: {
    title: "Page not found",
    text: "There is no page at this address.",
  },
  routeError: {
    title: "Something went wrong",
    text: "The page could not be shown. Reload it to try again.",
    reload: "Reload page",
  },
  backHome: "Go to the start page",
  pageTitle: "{{page}} · cmsy",
} as const;
