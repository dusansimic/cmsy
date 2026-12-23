import { cn } from "cn";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link, NavLink, useLocation } from "react-router";
import { ThemeToggle } from "@/components/theme-toggle";

export interface NavItem {
  to: string;
  label: string;
  /** Current only on this exact address. */
  end?: boolean;
  /** Also current on each address that starts with this. */
  section?: string;
}

interface Props {
  home?: string;
  nav?: NavItem[];
  actions?: ReactNode;
  /** For pages with tables. Other pages have a narrow column. */
  wide?: boolean;
  children: ReactNode;
}

export const navLinkClass =
  "block rounded-md px-2 py-1 text-sm text-muted-foreground hover:bg-muted hover:text-foreground aria-[current=page]:bg-muted aria-[current=page]:font-medium aria-[current=page]:text-foreground";

export function PageFrame({ home = "/", nav, actions, wide, children }: Props) {
  const { t } = useTranslation();
  const { pathname } = useLocation();
  const width = wide ? "max-w-5xl" : "max-w-3xl";

  return (
    <>
      <header className="border-b">
        <div className={cn("mx-auto w-full px-4 py-3", width)}>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <Link to={home} className="rounded-sm text-lg font-semibold tracking-tight">
              {t("appName")}
            </Link>
            <ThemeToggle />
          </div>
          {(nav || actions) && (
            <div className="mt-2 flex flex-wrap items-center justify-between gap-2">
              {nav && (
                <nav aria-label={t("nav.main")}>
                  <ul className="-ml-2 flex flex-wrap gap-1">
                    {nav.map(({ to, label, end, section }) => (
                      <li key={to}>
                        {section && pathname.startsWith(section) ? (
                          <Link to={to} aria-current="page" className={navLinkClass}>
                            {label}
                          </Link>
                        ) : (
                          <NavLink to={to} end={end} className={navLinkClass}>
                            {label}
                          </NavLink>
                        )}
                      </li>
                    ))}
                  </ul>
                </nav>
              )}
              {actions}
            </div>
          )}
        </div>
      </header>
      <main
        id="main"
        tabIndex={-1}
        className={cn(
          "mx-auto w-full flex-1 px-4",
          wide ? "max-w-5xl py-8" : "max-w-md py-12 sm:py-20",
        )}
      >
        {children}
      </main>
      <footer className="border-t">
        <p className={cn("mx-auto w-full px-4 py-4 text-sm text-muted-foreground", width)}>
          {t("footer.licence")}{" "}
          <a
            href="https://github.com/dusansimic/cmsy"
            className="rounded-sm underline underline-offset-4 hover:text-foreground"
          >
            {t("footer.source")}
          </a>
        </p>
      </footer>
    </>
  );
}
