import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { createBrowserRouter } from "react-router";
import { createScopes } from "@/api/scopes";
import { createTransport } from "@/api/transport";
import { App } from "@/app";
import { routes } from "@/routes";
import { syncTheme } from "@/stores/theme";
import "@/index.css";

syncTheme();

const router = createBrowserRouter(routes);
const scopes = createScopes(createTransport);

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App router={router} scopes={scopes} />
  </StrictMode>,
);
