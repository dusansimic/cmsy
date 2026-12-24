import { createRouterTransport, type ServiceImpl } from "@connectrpc/connect";
import { createMemoryRouter, type RouteObject } from "react-router";
import { render } from "vitest-browser-react";
import { createScopes } from "@/api/scopes";
import { App } from "@/app";
import { ApiTokenService } from "@/gen/cmsy/v1/api_tokens_pb";
import { AssetService } from "@/gen/cmsy/v1/assets_pb";
import { AuditService } from "@/gen/cmsy/v1/audit_pb";
import { AuthService, SetupService } from "@/gen/cmsy/v1/auth_pb";
import { EntryService } from "@/gen/cmsy/v1/entries_pb";
import { LocaleService } from "@/gen/cmsy/v1/locales_pb";
import { ProfileService } from "@/gen/cmsy/v1/profile_pb";
import { ProviderService } from "@/gen/cmsy/v1/providers_pb";
import { SchemaService } from "@/gen/cmsy/v1/schema_pb";
import { SystemService } from "@/gen/cmsy/v1/system_pb";
import { TenantService } from "@/gen/cmsy/v1/tenants_pb";
import { UserService } from "@/gen/cmsy/v1/users_pb";
import { WebhookService } from "@/gen/cmsy/v1/webhooks_pb";
import { routes as appRoutes } from "@/routes";

interface Services {
  apiTokens?: Partial<ServiceImpl<typeof ApiTokenService>>;
  assets?: Partial<ServiceImpl<typeof AssetService>>;
  audit?: Partial<ServiceImpl<typeof AuditService>>;
  auth?: Partial<ServiceImpl<typeof AuthService>>;
  entries?: Partial<ServiceImpl<typeof EntryService>>;
  locales?: Partial<ServiceImpl<typeof LocaleService>>;
  profile?: Partial<ServiceImpl<typeof ProfileService>>;
  provider?: Partial<ServiceImpl<typeof ProviderService>>;
  schema?: Partial<ServiceImpl<typeof SchemaService>>;
  setup?: Partial<ServiceImpl<typeof SetupService>>;
  system?: Partial<ServiceImpl<typeof SystemService>>;
  tenants?: Partial<ServiceImpl<typeof TenantService>>;
  users?: Partial<ServiceImpl<typeof UserService>>;
  webhooks?: Partial<ServiceImpl<typeof WebhookService>>;
}

interface Options extends Services {
  path?: string;
  routes?: RouteObject[];
}

/** Renders the full app at a path, with a server that is only in memory. */
export async function renderApp({ path = "/", routes = appRoutes, ...services }: Options = {}) {
  const scopes = createScopes(
    (interceptors) =>
      createRouterTransport(
        ({ service }) => {
          service(ApiTokenService, services.apiTokens ?? {});
          service(AssetService, services.assets ?? {});
          service(AuditService, services.audit ?? {});
          service(AuthService, services.auth ?? {});
          service(EntryService, services.entries ?? {});
          service(LocaleService, services.locales ?? {});
          service(ProfileService, services.profile ?? {});
          service(ProviderService, services.provider ?? {});
          service(SchemaService, services.schema ?? {});
          service(SetupService, {
            getSetupState: () => ({ setupRequired: false }),
            ...services.setup,
          });
          service(SystemService, { getInfo: () => ({ version: "1.2.3" }), ...services.system });
          service(TenantService, services.tenants ?? {});
          service(UserService, services.users ?? {});
          service(WebhookService, services.webhooks ?? {});
        },
        { transport: { interceptors } },
      ),
    { queries: { retry: false }, mutations: { gcTime: 0 } },
  );
  const router = createMemoryRouter(routes, { initialEntries: [path] });
  const screen = await render(<App router={router} scopes={scopes} />);
  return Object.assign(screen, { router, scopes });
}
