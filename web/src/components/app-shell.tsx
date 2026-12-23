import { useEffect, useRef } from "react";
import { useTranslation } from "react-i18next";
import { Link, Outlet, ScrollRestoration, useLocation } from "react-router";
import { ThemeToggle } from "@/components/theme-toggle";

/** Moves the focus to the content after a navigation, as a full page load does. */
function useFocusOnNavigation() {
  const { pathname } = useLocation();
  const main = useRef<HTMLElement>(null);
  const previous = useRef(pathname);

  useEffect(() => {
    if (previous.current !== pathname) {
      previous.current = pathname;
      main.current?.focus();
    }
  }, [pathname]);

  return main;
}

export function AppShell() {
  const { t } = useTranslation();
  const main = useFocusOnNavigation();

  return (
    <div className="flex min-h-svh flex-col">
      <a
        href="#main"
        className="sr-only rounded-md bg-primary text-primary-foreground focus:not-sr-only focus:absolute focus:top-2 focus:left-2 focus:z-10 focus:px-3 focus:py-2"
      >
        {t("skipToContent")}
      </a>
      <header className="border-b">
        <div className="mx-auto flex w-full max-w-3xl items-center justify-between px-4 py-3">
          <Link to="/" className="rounded-sm text-lg font-semibold tracking-tight">
            {t("appName")}
          </Link>
          <ThemeToggle />
        </div>
      </header>
      <main
        id="main"
        ref={main}
        tabIndex={-1}
        className="mx-auto w-full max-w-md flex-1 px-4 py-16 sm:py-24"
      >
        <Outlet />
      </main>
      <footer className="border-t">
        <p className="mx-auto w-full max-w-3xl px-4 py-4 text-sm text-muted-foreground">
          {t("footer.licence")}{" "}
          <a
            href="https://github.com/dusansimic/cmsy"
            className="rounded-sm underline underline-offset-4 hover:text-foreground"
          >
            {t("footer.source")}
          </a>
        </p>
      </footer>
      <ScrollRestoration />
    </div>
  );
}
