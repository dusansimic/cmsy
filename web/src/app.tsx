import { useEffect } from "react";
import { I18nextProvider } from "react-i18next";
import type { DataRouter } from "react-router";
import { RouterProvider } from "react-router/dom";
import { ScopesContext } from "@/api/scope-context";
import type { Scopes } from "@/api/scopes";
import { i18n } from "@/i18n";
import { loginPath } from "@/lib/paths";

interface AppProps {
  router: DataRouter;
  scopes: Scopes;
}

export function App({ router, scopes }: AppProps) {
  // A session ended: go to the login page of that account, and come back later.
  useEffect(
    () =>
      scopes.onSignedOut((scope) => {
        const login = loginPath(scope);
        const location = router.state.navigation.location ?? router.state.location;
        if (location.pathname === login) {
          return;
        }
        const next = encodeURIComponent(location.pathname + location.search);
        void router.navigate(`${login}?next=${next}`).then(scopes.reset);
      }),
    [router, scopes],
  );

  return (
    <I18nextProvider i18n={i18n}>
      <ScopesContext.Provider value={scopes}>
        <RouterProvider router={router} />
      </ScopesContext.Provider>
    </I18nextProvider>
  );
}
