import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";

/** The heading and the browser title of a page. */
export function PageHeading({ title, children }: { title: string; children?: ReactNode }) {
  const { t } = useTranslation();

  return (
    <div className="space-y-2">
      <title>{t("pageTitle", { page: title })}</title>
      <h1 className="text-2xl font-semibold tracking-tight text-balance wrap-break-word sm:text-3xl">
        {title}
      </h1>
      {children && <p className="text-base text-pretty text-muted-foreground">{children}</p>}
    </div>
  );
}
