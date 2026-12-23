import type { Transport } from "@connectrpc/connect";
import { TransportProvider } from "@connectrpc/connect-query";
import { type QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { I18nextProvider } from "react-i18next";
import type { DataRouter } from "react-router";
import { RouterProvider } from "react-router/dom";
import { i18n } from "@/i18n";

interface AppProps {
  router: DataRouter;
  transport: Transport;
  queryClient: QueryClient;
}

export function App({ router, transport, queryClient }: AppProps) {
  return (
    <I18nextProvider i18n={i18n}>
      <TransportProvider transport={transport}>
        <QueryClientProvider client={queryClient}>
          <RouterProvider router={router} />
        </QueryClientProvider>
      </TransportProvider>
    </I18nextProvider>
  );
}
