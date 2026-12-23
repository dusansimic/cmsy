import { useQuery } from "@connectrpc/connect-query";
import { cn } from "cn";
import { useId } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { useScope } from "@/api/scope-context";
import { DataTable } from "@/components/data-table";
import { PageHeading } from "@/components/page-heading";
import { EmptyState, LoadError, Loading } from "@/components/query-state";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { ContentTypeKind, SchemaService } from "@/gen/cmsy/v1/schema_pb";
import { homePath } from "@/lib/paths";

export function TypesPage() {
  const { t } = useTranslation();
  const base = `${homePath(useScope())}/types`;
  const limitId = useId();
  const list = useQuery(SchemaService.method.listContentTypes);
  const full = list.data !== undefined && list.data.types.length >= list.data.maxTypes;

  const content = () => {
    if (!list.data) {
      return list.isError ? <LoadError error={list.error} onRetry={list.refetch} /> : <Loading />;
    }
    if (list.data.types.length === 0) {
      return <EmptyState title={t("types.emptyTitle")} text={t("types.emptyText")} />;
    }
    return (
      <DataTable
        label={t("types.title")}
        rows={list.data.types}
        rowKey={(type) => type.id}
        rowClassName={(type) => (type.hidden ? "bg-muted/50 text-muted-foreground" : undefined)}
        columns={[
          { header: t("types.label") },
          { header: t("types.apiName") },
          { header: t("types.kind") },
          { header: t("types.fieldCount") },
          { header: t("types.state") },
        ]}
        renderCells={(type) => [
          <Link
            key="label"
            to={`${base}/${type.name}`}
            className={cn("rounded-sm underline underline-offset-4", !type.hidden && "font-medium")}
          >
            {type.label}
          </Link>,
          <code key="name">{type.name}</code>,
          type.kind === ContentTypeKind.SINGLE ? t("types.single") : t("types.collection"),
          String(type.fields.length),
          (type.hidden || type.public) && (
            <span key="state" className="inline-flex flex-wrap justify-end gap-1">
              {type.hidden && <Badge variant="secondary">{t("types.hiddenBadge")}</Badge>}
              {type.public && <Badge variant="outline">{t("types.publicBadge")}</Badge>}
            </span>
          ),
        ]}
      />
    );
  };

  return (
    <div className="space-y-6">
      <PageHeading title={t("types.title")}>{t("types.lead")}</PageHeading>
      <div className="space-y-2">
        {full ? (
          <>
            <Button
              disabled
              focusableWhenDisabled
              className="aria-disabled:opacity-50"
              aria-describedby={limitId}
            >
              {t("types.add")}
            </Button>
            <p id={limitId} className="text-sm text-muted-foreground">
              {t("types.limit", { max: list.data?.maxTypes })}
            </p>
          </>
        ) : (
          <Link to={`${base}/new`} className={buttonVariants()}>
            {t("types.add")}
          </Link>
        )}
      </div>
      {content()}
    </div>
  );
}
