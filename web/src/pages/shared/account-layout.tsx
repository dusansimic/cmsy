import { useMutation, useQuery } from "@connectrpc/connect-query";
import { LogOut } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Outlet, useNavigate } from "react-router";
import { isSignedOut } from "@/api/errors";
import { useScope, useScopes } from "@/api/scope-context";
import { useErrorText } from "@/api/use-error-text";
import { type NavItem, PageFrame } from "@/components/page-frame";
import { LoadError, Loading } from "@/components/query-state";
import { Button } from "@/components/ui/button";
import { AuthService } from "@/gen/cmsy/v1/auth_pb";
import { type GetMeResponse, ProfileService } from "@/gen/cmsy/v1/profile_pb";
import { homePath, loginPath } from "@/lib/paths";
import { useNoticeStore } from "@/stores/notices";
import { MeContext } from "./me";

function SignOut() {
  const { t } = useTranslation();
  const scope = useScope();
  const scopes = useScopes();
  const navigate = useNavigate();
  const errorText = useErrorText();
  const show = useNoticeStore((state) => state.show);
  const logout = useMutation(AuthService.method.logout);

  const signOut = async () => {
    try {
      await logout.mutateAsync({});
    } catch (error) {
      show(errorText(error));
      return;
    }
    // Leave the page first, so that it does not load the data again.
    await navigate(loginPath(scope));
    scopes.reset();
  };

  return (
    <Button
      variant="ghost"
      size="sm"
      disabled={logout.isPending}
      focusableWhenDisabled
      onClick={() => void signOut()}
    >
      <LogOut aria-hidden="true" />
      {t("nav.signOut")}
    </Button>
  );
}

/**
 * The frame of the pages of a signed-in account. Without a session, the call
 * GetMe fails and the app goes to the login page. The server checks the rights
 * of each call, so the navigation by role is only for comfort.
 */
export function AccountLayout({ nav }: { nav: (me: GetMeResponse) => NavItem[] }) {
  const scope = useScope();
  const me = useQuery(ProfileService.method.getMe);

  if (!me.data) {
    return (
      <PageFrame wide>
        {me.isError && !isSignedOut(me.error) ? (
          <LoadError error={me.error} onRetry={me.refetch} />
        ) : (
          <Loading />
        )}
      </PageFrame>
    );
  }
  return (
    <MeContext.Provider value={me.data}>
      <PageFrame wide home={homePath(scope)} nav={nav(me.data)} actions={<SignOut />}>
        <Outlet />
      </PageFrame>
    </MeContext.Provider>
  );
}
