import { useQuery } from "@connectrpc/connect-query";
import { useEffect, useRef } from "react";
import { useTranslation } from "react-i18next";
import { useLocation } from "react-router";
import { useScope } from "@/api/scope-context";
import { EntryService } from "@/gen/cmsy/v1/entries_pb";
import { Role } from "@/gen/cmsy/v1/types_pb";
import { homePath } from "@/lib/paths";
import { AccountLayout } from "../shared/account-layout";

export function TenantLayout() {
  const { t } = useTranslation();
  const home = homePath(useScope());
  const { pathname } = useLocation();
  const counts = useQuery(EntryService.method.getReviewCounts);
  const { refetch } = counts;

  // The numbers change while the user works, so load them on each new page.
  const seen = useRef(pathname);
  useEffect(() => {
    if (seen.current !== pathname) {
      seen.current = pathname;
      void refetch();
    }
  }, [pathname, refetch]);

  const ready = Number(counts.data?.ready ?? 0);
  const sentBack = Number(counts.data?.sentBack ?? 0);

  return (
    <AccountLayout
      nav={({ user }) => {
        const editor = user?.role === Role.EDITOR || user?.role === Role.ADMIN;
        return [
          { to: home, label: t("nav.home"), end: true, section: `${home}/content/` },
          { to: `${home}/media`, label: t("nav.media") },
          ...(editor
            ? [
                {
                  to: `${home}/review`,
                  label: ready > 0 ? t("nav.reviewCount", { count: ready }) : t("nav.review"),
                },
              ]
            : []),
          ...(sentBack > 0 || pathname === `${home}/sent-back`
            ? [
                {
                  to: `${home}/sent-back`,
                  label:
                    sentBack > 0 ? t("nav.sentBackCount", { count: sentBack }) : t("nav.sentBack"),
                },
              ]
            : []),
          ...(editor
            ? [
                { to: `${home}/types`, label: t("nav.types") },
                { to: `${home}/languages`, label: t("nav.languages") },
              ]
            : []),
          ...(user?.role === Role.ADMIN
            ? [
                { to: `${home}/users`, label: t("nav.users") },
                { to: `${home}/api-tokens`, label: t("nav.apiTokens") },
                { to: `${home}/webhooks`, label: t("nav.webhooks") },
                { to: `${home}/audit`, label: t("nav.audit") },
              ]
            : []),
          { to: `${home}/profile`, label: t("nav.profile") },
        ];
      }}
    />
  );
}
