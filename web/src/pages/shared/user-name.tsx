import { useTranslation } from "react-i18next";
import type { User } from "@/gen/cmsy/v1/types_pb";

/** The name of a user, with the email below it. */
export function UserName({ user }: { user: User }) {
  const { t } = useTranslation();

  return (
    <>
      <span className="block font-medium">{user.name || user.email}</span>
      {user.name && <span className="text-muted-foreground">{user.email}</span>}
      {user.emailUnverified && (
        <span className="block text-xs text-destructive">{t("users.emailUnverified")}</span>
      )}
    </>
  );
}
