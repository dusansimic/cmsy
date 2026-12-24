import type { ComponentType } from "react";
import type { RouteObject } from "react-router";
import { AppShell } from "@/components/app-shell";
import { FirstLoad } from "@/components/first-load";
import { NotFoundPage } from "@/pages/not-found-page";
import { RouteError } from "@/pages/route-error";
import { StartPage } from "@/pages/start-page";

/** Loads the code of a page only when the user opens it. */
function lazyPage<Name extends string>(
  load: () => Promise<Record<Name, ComponentType>>,
  name: Name,
): RouteObject["lazy"] {
  return async () => ({ Component: (await load())[name] });
}

const tenantRoot = () => import("@/pages/public/tenant-root");
const login = () => import("@/pages/public/login-page");
const reset = () => import("@/pages/public/reset-page");
const profile = () => import("@/pages/shared/profile-page");
const audit = () => import("@/pages/shared/audit-page");
const tenant = () => import("@/pages/admin/tenant-page");
const guard = () => import("@/pages/tenant/role-only");
const apiTokens = () => import("@/pages/shared/api-tokens-page");
const webhooks = () => import("@/pages/shared/webhooks-page");
const type = () => import("@/pages/tenant/types/type-page");
const content = () => import("@/pages/tenant/entries/content-pages");
const review = () => import("@/pages/tenant/entries/review-pages");

export const routes: RouteObject[] = [
  {
    Component: AppShell,
    HydrateFallback: FirstLoad,
    children: [
      {
        ErrorBoundary: RouteError,
        children: [
          { index: true, Component: StartPage },
          {
            path: "setup",
            lazy: lazyPage(() => import("@/pages/public/setup-page"), "SetupPage"),
          },
          { path: "admin/login", lazy: lazyPage(login, "AdminLoginPage") },
          { path: "admin/reset", lazy: lazyPage(reset, "AdminResetPage") },
          {
            path: "admin/provider-test",
            lazy: lazyPage(() => import("@/pages/admin/provider-test-page"), "ProviderTestPage"),
          },
          {
            path: "admin",
            lazy: lazyPage(() => import("@/pages/admin/admin-layout"), "AdminLayout"),
            children: [
              {
                index: true,
                lazy: lazyPage(() => import("@/pages/admin/tenants-page"), "TenantsPage"),
              },
              {
                path: "tenants/:slug",
                lazy: lazyPage(tenant, "TenantPage"),
                children: [
                  { index: true, lazy: lazyPage(tenant, "TenantGeneralPage") },
                  {
                    path: "provider",
                    lazy: lazyPage(() => import("@/pages/admin/provider-page"), "ProviderPage"),
                  },
                  { path: "users", lazy: lazyPage(tenant, "TenantUsersPage") },
                ],
              },
              {
                path: "waiting",
                lazy: lazyPage(
                  () => import("@/pages/admin/waiting-users-page"),
                  "WaitingUsersPage",
                ),
              },
              { path: "audit", lazy: lazyPage(audit, "AuditPage") },
              { path: "profile", lazy: lazyPage(profile, "ProfilePage") },
            ],
          },
          {
            path: "t/:slug",
            lazy: lazyPage(tenantRoot, "TenantRoot"),
            children: [
              { path: "login", lazy: lazyPage(login, "TenantLoginPage") },
              {
                path: "waiting",
                lazy: lazyPage(() => import("@/pages/public/waiting-page"), "WaitingPage"),
              },
              {
                path: "invite",
                lazy: lazyPage(() => import("@/pages/public/invite-page"), "InvitePage"),
              },
              { path: "reset", lazy: lazyPage(reset, "TenantResetPage") },
              {
                lazy: lazyPage(() => import("@/pages/tenant/tenant-layout"), "TenantLayout"),
                children: [
                  {
                    index: true,
                    lazy: lazyPage(() => import("@/pages/tenant/home-page"), "HomePage"),
                  },
                  { path: "content/:type", lazy: lazyPage(content, "ContentPage") },
                  { path: "content/:type/:entry", lazy: lazyPage(content, "EntryPage") },
                  { path: "sent-back", lazy: lazyPage(review, "SentBackPage") },
                  {
                    path: "media",
                    lazy: lazyPage(() => import("@/pages/tenant/media/media-page"), "MediaPage"),
                  },
                  {
                    path: "media/:asset",
                    lazy: lazyPage(() => import("@/pages/tenant/media/asset-page"), "AssetPage"),
                  },
                  {
                    lazy: lazyPage(guard, "EditorOnly"),
                    children: [
                      { path: "review", lazy: lazyPage(review, "ReviewPage") },
                      {
                        path: "types",
                        lazy: lazyPage(
                          () => import("@/pages/tenant/types/types-page"),
                          "TypesPage",
                        ),
                      },
                      { path: "types/new", lazy: lazyPage(type, "TypePage") },
                      { path: "types/:type", lazy: lazyPage(type, "TypePage") },
                      {
                        path: "languages",
                        lazy: lazyPage(
                          () => import("@/pages/tenant/languages-page"),
                          "LanguagesPage",
                        ),
                      },
                    ],
                  },
                  {
                    lazy: lazyPage(guard, "AdminOnly"),
                    children: [
                      {
                        path: "users",
                        lazy: lazyPage(() => import("@/pages/shared/users-page"), "UsersPage"),
                      },
                      { path: "api-tokens", lazy: lazyPage(apiTokens, "ApiTokensPage") },
                      { path: "webhooks", lazy: lazyPage(webhooks, "WebhooksPage") },
                      { path: "webhooks/:webhook", lazy: lazyPage(webhooks, "DeliveriesPage") },
                      { path: "audit", lazy: lazyPage(audit, "AuditPage") },
                    ],
                  },
                  { path: "profile", lazy: lazyPage(profile, "ProfilePage") },
                ],
              },
            ],
          },
          { path: "*", Component: NotFoundPage },
        ],
      },
    ],
  },
];
