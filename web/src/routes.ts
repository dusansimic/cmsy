import type { RouteObject } from "react-router";
import { AppShell } from "@/components/app-shell";
import { NotFoundPage } from "@/pages/not-found-page";
import { RouteError } from "@/pages/route-error";
import { StartPage } from "@/pages/start-page";

export const routes: RouteObject[] = [
  {
    Component: AppShell,
    children: [
      {
        // An error in a page keeps the header and the footer.
        ErrorBoundary: RouteError,
        children: [
          { index: true, Component: StartPage },
          { path: "*", Component: NotFoundPage },
        ],
      },
    ],
  },
];
