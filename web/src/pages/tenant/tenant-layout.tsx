import { useTranslation } from "react-i18next";
import { useScope } from "@/api/scope-context";
import { Role } from "@/gen/cmsy/v1/types_pb";
import { homePath } from "@/lib/paths";
import { AccountLayout } from "../shared/account-layout";

export function TenantLayout() {
  const { t } = useTranslation();
  const home = homePath(useScope());

  return (
    <AccountLayout
      nav={({ user }) => [
        { to: home, label: t("nav.home"), end: true },
        ...(user?.role === Role.EDITOR || user?.role === Role.ADMIN
          ? [
              { to: `${home}/types`, label: t("nav.types") },
              { to: `${home}/languages`, label: t("nav.languages") },
            ]
          : []),
        ...(user?.role === Role.ADMIN
          ? [
              { to: `${home}/users`, label: t("nav.users") },
              { to: `${home}/audit`, label: t("nav.audit") },
            ]
          : []),
        { to: `${home}/profile`, label: t("nav.profile") },
      ]}
    />
  );
}
