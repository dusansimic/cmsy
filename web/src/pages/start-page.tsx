import { useQuery } from "@connectrpc/connect-query";
import { useRef } from "react";
import { useTranslation } from "react-i18next";
import { PageHeading } from "@/components/page-heading";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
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

export function StartPage() {
  const { t } = useTranslation();

  return (
    <div className="space-y-8">
      <title>{t("appName")}</title>
      <PageHeading title={t("start.title")}>{t("start.lead")}</PageHeading>
      <Card>
        <CardHeader>
          <h2 className="font-medium">{t("start.server")}</h2>
        </CardHeader>
        <CardContent>
          <ServerInfo />
        </CardContent>
      </Card>
    </div>
  );
}
