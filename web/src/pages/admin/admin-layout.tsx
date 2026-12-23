import { useTranslation } from "react-i18next";
import { ScopeProvider } from "@/api/scope-provider";
import { AccountLayout } from "../shared/account-layout";

export function AdminLayout() {
  const { t } = useTranslation();

  return (
    <ScopeProvider deployment>
      <AccountLayout
        nav={() => [
          { to: "/admin", label: t("nav.tenants"), end: true },
          { to: "/admin/waiting", label: t("nav.waiting") },
          { to: "/admin/audit", label: t("nav.audit") },
          { to: "/admin/profile", label: t("nav.profile") },
        ]}
      />
    </ScopeProvider>
  );
}
