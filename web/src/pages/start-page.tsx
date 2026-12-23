import { useQuery } from "@connectrpc/connect-query";
import { useRef } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { ScopeProvider } from "@/api/scope-provider";
import { PageFrame } from "@/components/page-frame";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button, buttonVariants } from "@/components/ui/button";
import { Card, CardContent, CardHeader } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { SetupService } from "@/gen/cmsy/v1/auth_pb";
import { SystemService } from "@/gen/cmsy/v1/system_pb";

function ServerInfo() {
  const { t } = useTranslation();
  const { data, isError, isPending, refetch } = useQuery(SystemService.method.getInfo);
  const region = useRef<HTMLDivElement>(null);

  const retry = () => {
    // The button goes away during the request. Keep the focus at the same place.
    region.current?.focus();
    void refetch();
  };

  return (
    <div ref={region} tabIndex={-1} className="rounded-sm">
      {/* This element stays in the page, so that screen readers announce its changes. */}
      {/* oxlint-disable-next-line jsx-a11y/prefer-tag-over-role -- <output> cannot contain a list. */}
      <div role="status">
        {isPending && (
          <>
            <span className="sr-only">{t("start.loading")}</span>
            <Skeleton className="h-5 w-full" />
          </>
        )}
        {data && (
          <dl className="flex justify-between gap-4">
            <dt className="text-muted-foreground">{t("start.version")}</dt>
            <dd className="font-mono break-all">{data.version}</dd>
          </dl>
        )}
      </div>
      {isError && !data && (
        <div className="space-y-3">
          <Alert variant="destructive">
            <AlertTitle>{t("start.errorTitle")}</AlertTitle>
            <AlertDescription>{t("start.errorText")}</AlertDescription>
          </Alert>
          <Button variant="outline" onClick={retry}>
            {t("start.retry")}
          </Button>
        </div>
      )}
    </div>
  );
}

/** The way to the next page. It shows no tenants: they are not public. */
function NextStep() {
  const { t } = useTranslation();
  // An error shows nothing here: the server card below shows it.
  const setup = useQuery(SetupService.method.getSetupState, {}, { meta: { public: true } });

  if (!setup.data) {
    return setup.isPending ? <Skeleton className="h-16 w-full" /> : null;
  }
  const required = setup.data.setupRequired;
  return (
    <div className="space-y-3">
      <p className="text-muted-foreground">
        {required ? t("start.setupText") : t("start.signInText")}
      </p>
      <Link to={required ? "/setup" : "/admin/login"} className={buttonVariants()}>
        {required ? t("start.setupLink") : t("start.adminLink")}
      </Link>
    </div>
  );
}

export function StartPage() {
  const { t } = useTranslation();

  return (
    <ScopeProvider deployment>
      <PageFrame>
        <div className="space-y-8">
          <title>{t("appName")}</title>
          <div className="space-y-2">
            <h1 className="text-3xl font-semibold tracking-tight text-balance">
              {t("start.title")}
            </h1>
            <p className="text-base text-pretty text-muted-foreground">{t("start.lead")}</p>
          </div>
          <NextStep />
          <Card>
            <CardHeader>
              <h2 className="font-medium">{t("start.server")}</h2>
            </CardHeader>
            <CardContent>
              <ServerInfo />
            </CardContent>
          </Card>
        </div>
      </PageFrame>
    </ScopeProvider>
  );
}
