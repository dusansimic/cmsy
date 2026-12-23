import { QueryClient } from "@tanstack/react-query";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { createBrowserRouter } from "react-router";
import { createTransport } from "@/api/transport";
import { App } from "@/app";
import { routes } from "@/routes";
import { syncTheme } from "@/stores/theme";
import "@/index.css";

syncTheme();

const router = createBrowserRouter(routes);
const transport = createTransport();
const queryClient = new QueryClient({ defaultOptions: { queries: { retry: 1 } } });

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App router={router} transport={transport} queryClient={queryClient} />
  </StrictMode>,
);
