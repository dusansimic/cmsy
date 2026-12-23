import { createRouterTransport, type ServiceImpl } from "@connectrpc/connect";
import { QueryClient } from "@tanstack/react-query";
import { createMemoryRouter, type RouteObject } from "react-router";
import { render } from "vitest-browser-react";
import { App } from "@/app";
import { SystemService } from "@/gen/cmsy/v1/system_pb";
import { routes as appRoutes } from "@/routes";

interface Options {
  path?: string;
  system?: Partial<ServiceImpl<typeof SystemService>>;
  routes?: RouteObject[];
}

/** Renders the full app at a path, with a server that is only in memory. */
export function renderApp({ path = "/", system = {}, routes = appRoutes }: Options = {}) {
  const transport = createRouterTransport(({ service }) => {
    service(SystemService, { getInfo: () => ({ version: "1.2.3" }), ...system });
  });
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const router = createMemoryRouter(routes, { initialEntries: [path] });
  return render(<App router={router} transport={transport} queryClient={queryClient} />);
}
