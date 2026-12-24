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
import { type ContentType, ContentTypeKind, SchemaService } from "@/gen/cmsy/v1/schema_pb";
import { homePath } from "@/lib/paths";

/** The content types or the block types, with their limit. */
function TypeList({ types, max, block }: { types: ContentType[]; max: number; block: boolean }) {
  const { t } = useTranslation();
  const base = `${homePath(useScope())}/types`;
  const limitId = useId();
  const add = t(block ? "types.addBlock" : "types.add");

  return (
    <>
      <div className="space-y-2">
        {types.length >= max ? (
          <>
            <Button
              disabled
              focusableWhenDisabled
              className="aria-disabled:opacity-50"
              aria-describedby={limitId}
            >
              {add}
            </Button>
            <p id={limitId} className="text-sm text-muted-foreground">
              {t(block ? "types.blockLimit" : "types.limit", { max })}
            </p>
          </>
        ) : (
          <Link to={block ? `${base}/new?kind=block` : `${base}/new`} className={buttonVariants()}>
            {add}
          </Link>
        )}
      </div>
      {types.length === 0 ? (
        <EmptyState
          title={t(block ? "types.emptyBlockTitle" : "types.emptyTitle")}
          text={t(block ? "types.emptyBlockText" : "types.emptyText")}
        />
      ) : (
        <DataTable
          label={t(block ? "types.blockTitle" : "types.title")}
          rows={types}
          rowKey={(type) => type.id}
          rowClassName={(type) => (type.hidden ? "bg-muted/50 text-muted-foreground" : undefined)}
          columns={[
            { header: t("types.label") },
            { header: t("types.apiName") },
            ...(block ? [] : [{ header: t("types.kind") }]),
            { header: t("types.fieldCount") },
            { header: t("types.state") },
          ]}
          renderCells={(type) => [
            <Link
              key="label"
              to={`${base}/${type.name}`}
              className={cn(
                "rounded-sm underline underline-offset-4",
                !type.hidden && "font-medium",
              )}
            >
              {type.label}
            </Link>,
            <code key="name">{type.name}</code>,
            ...(block
              ? []
              : [type.kind === ContentTypeKind.SINGLE ? t("types.single") : t("types.collection")]),
            String(type.fields.length),
            (type.hidden || type.public) && (
              <span key="state" className="inline-flex flex-wrap justify-end gap-1">
                {type.hidden && <Badge variant="secondary">{t("types.hiddenBadge")}</Badge>}
                {type.public && <Badge variant="outline">{t("types.publicBadge")}</Badge>}
              </span>
            ),
          ]}
        />
      )}
    </>
  );
}

const isBlock = (type: ContentType) => type.kind === ContentTypeKind.BLOCK;

export function TypesPage() {
  const { t } = useTranslation();
  const blocksId = useId();
  const list = useQuery(SchemaService.method.listContentTypes);

  return (
    <div className="space-y-10">
      <div className="space-y-6">
        <PageHeading title={t("types.title")}>{t("types.lead")}</PageHeading>
        {list.data ? (
          <TypeList
            types={list.data.types.filter((type) => !isBlock(type))}
            max={list.data.maxTypes}
            block={false}
          />
        ) : list.isError ? (
          <LoadError error={list.error} onRetry={list.refetch} />
        ) : (
          <Loading />
        )}
      </div>
      {list.data && (
        <section aria-labelledby={blocksId} className="space-y-6">
          <div className="space-y-1">
            <h2 id={blocksId} className="text-xl font-semibold">
              {t("types.blockTitle")}
            </h2>
            <p className="text-muted-foreground">{t("types.blockLead")}</p>
          </div>
          <TypeList types={list.data.types.filter(isBlock)} max={list.data.maxBlockTypes} block />
        </section>
      )}
    </div>
  );
}
