import { useEffect, useRef } from "react";
import { useTranslation } from "react-i18next";
import { Outlet, ScrollRestoration, useLocation } from "react-router";
import { Notices } from "@/components/notices";

/** Moves the focus to the content after a navigation, as a full page load does. */
function useFocusOnNavigation() {
  const { pathname } = useLocation();
  const previous = useRef(pathname);

  useEffect(() => {
    if (previous.current !== pathname) {
      previous.current = pathname;
      document.getElementById("main")?.focus();
    }
  }, [pathname]);
}

/** The parts that all pages have. Each page or layout adds a PageFrame. */
export function AppShell() {
  const { t } = useTranslation();
  useFocusOnNavigation();

  return (
    <div className="flex min-h-svh flex-col">
      <a
        href="#main"
        className="sr-only rounded-md bg-primary text-primary-foreground focus:not-sr-only focus:absolute focus:top-2 focus:left-2 focus:z-10 focus:px-3 focus:py-2"
      >
        {t("skipToContent")}
      </a>
      <Outlet />
      <Notices />
      <ScrollRestoration />
    </div>
  );
}
