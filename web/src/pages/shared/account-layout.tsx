import { useMutation, useQuery } from "@connectrpc/connect-query";
import { LogOut } from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Outlet, useNavigate } from "react-router";
import { isSignedOut } from "@/api/errors";
import { useScope, useScopes } from "@/api/scope-context";
import { useErrorText } from "@/api/use-error-text";
import { ConfirmDialog, returnFocusTo } from "@/components/dialogs";
import { type NavItem, PageFrame } from "@/components/page-frame";
import { LoadError, Loading } from "@/components/query-state";
import { Button } from "@/components/ui/button";
import { AuthService } from "@/gen/cmsy/v1/auth_pb";
import { type GetMeResponse, ProfileService } from "@/gen/cmsy/v1/profile_pb";
import { homePath, loginPath } from "@/lib/paths";
import { useNoticeStore } from "@/stores/notices";
import { dropEdits, saveEdits } from "../tenant/entries/unsaved";
import { claimUploads, dropUploads, hasRunningUploads } from "../tenant/media/upload-store";
import { MeContext, useMe } from "./me";

/** Sign out waits this long for a save, before it asks about the edits. */
const saveWaitMs = 1000;

function SignOut() {
  const { t } = useTranslation();
  const scope = useScope();
  const scopes = useScopes();
  const navigate = useNavigate();
  const errorText = useErrorText();
  const show = useNoticeStore((state) => state.show);
  const logout = useMutation(AuthService.method.logout);
  const { tenant, user } = useMe();
  const owner = [tenant?.slug ?? "", user?.id ?? ""] as const;
  const [saving, setSaving] = useState(false);
  const [asking, setAsking] = useState<{ button: HTMLElement; uploads: boolean }>();

  const signOut = async () => {
    await logout.mutateAsync({});
    dropEdits(...owner);
    // The list has the names of the files of this user.
    dropUploads(owner[0]);
    // Leave the page first, so that it does not load the data again.
    await navigate(loginPath(scope));
    scopes.reset();
  };

  const start = async (button: HTMLElement) => {
    setSaving(true);
    const late = new Promise<boolean>((resolve) => setTimeout(resolve, saveWaitMs, false));
    const saved = await Promise.race([saveEdits(...owner), late]);
    setSaving(false);
    const uploading = hasRunningUploads(owner[0]);
    if (!saved || uploading) {
      setAsking({ button, uploads: saved });
      return;
    }
    await signOut().catch((error: unknown) => show(errorText(error)));
  };

  return (
    <>
      <Button
        variant="ghost"
        size="sm"
        disabled={saving || logout.isPending}
        focusableWhenDisabled
        onClick={(event) => void start(event.currentTarget)}
      >
        <LogOut aria-hidden="true" />
        {t("nav.signOut")}
      </Button>
      {asking && (
        <ConfirmDialog
          title={t(asking.uploads ? "signOutUploads.title" : "signOutUnsaved.title")}
          description={t(asking.uploads ? "signOutUploads.text" : "signOutUnsaved.text")}
          confirmLabel={t("signOutUnsaved.confirm")}
          onConfirm={signOut}
          onClose={() => setAsking(undefined)}
          returnFocus={returnFocusTo(asking.button)}
        />
      )}
    </>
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
  const tenant = me.data?.tenant?.slug;
  const user = me.data?.user?.id;
  const maxBytes = Number(me.data?.maxUploadBytes ?? 0);
  const { refetch } = me;

  useEffect(() => {
    if (tenant && user) {
      // Without a session, this call goes to the login page.
      claimUploads(tenant, user, maxBytes, () => void refetch());
    }
  }, [tenant, user, maxBytes, refetch]);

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
