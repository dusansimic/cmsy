import { useQuery } from "@connectrpc/connect-query";
import { useId } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { useScope } from "@/api/scope-context";
import { PageHeading } from "@/components/page-heading";
import { LoadError, Loading } from "@/components/query-state";
import { buttonVariants } from "@/components/ui/button";
import { EntryService } from "@/gen/cmsy/v1/entries_pb";
import { ContentTypeKind, SchemaService } from "@/gen/cmsy/v1/schema_pb";
import { Role } from "@/gen/cmsy/v1/types_pb";
import { useLabels } from "@/lib/labels";
import { homePath } from "@/lib/paths";
import { useMe } from "../shared/me";

export function HomePage() {
  const { t } = useTranslation();
  const labels = useLabels();
  const home = homePath(useScope());
  const { user, tenant } = useMe();
  const contentId = useId();
  const reviewId = useId();
  const list = useQuery(SchemaService.method.listContentTypes);
  const counts = useQuery(EntryService.method.getReviewCounts);
  const editor = user?.role === Role.EDITOR || user?.role === Role.ADMIN;
  const types = list.data?.types.filter(
    (type) => !type.hidden && type.kind !== ContentTypeKind.BLOCK,
  );
  const ready = Number(counts.data?.ready ?? 0);
  const sentBack = Number(counts.data?.sentBack ?? 0);
  const linkClass = "rounded-sm underline underline-offset-4";

  const content = () => {
    if (!types) {
      return list.isError ? <LoadError error={list.error} onRetry={list.refetch} /> : <Loading />;
    }
    if (types.length === 0) {
      return (
        <div className="space-y-3 rounded-xl border border-dashed p-6">
          <p>{t(editor ? "home.noTypesEditor" : "home.noTypesWriter")}</p>
          {editor && (
            <Link to={`${home}/types/new`} className={buttonVariants()}>
              {t("home.createType")}
            </Link>
          )}
        </div>
      );
    }
    return (
      <ul className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
        {types.map((type) => (
          <li key={type.id}>
            <Link
              to={`${home}/content/${type.name}`}
              className="block rounded-xl border p-4 hover:bg-muted"
            >
              <span className="block font-medium wrap-anywhere">{type.label}</span>
              <span className="text-sm text-muted-foreground">
                {type.kind === ContentTypeKind.SINGLE ? t("types.single") : t("types.collection")}
              </span>
            </Link>
          </li>
        ))}
      </ul>
    );
  };

  return (
    <div className="space-y-8">
      <PageHeading title={t("welcome.title", { name: user?.name || user?.email || "" })}>
        {user && t("welcome.role", { tenant: tenant?.name ?? "", role: labels.role(user.role) })}
      </PageHeading>
      {((editor && ready > 0) || sentBack > 0) && (
        <section aria-labelledby={reviewId} className="space-y-2">
          <h2 id={reviewId} className="text-lg font-medium">
            {t("home.review")}
          </h2>
          <ul className="space-y-1">
            {editor && ready > 0 && (
              <li>
                <Link to={`${home}/review`} className={linkClass}>
                  {t("home.ready", { count: ready })}
                </Link>
              </li>
            )}
            {sentBack > 0 && (
              <li>
                <Link to={`${home}/sent-back`} className={linkClass}>
                  {t("home.sentBack", { count: sentBack })}
                </Link>
              </li>
            )}
          </ul>
        </section>
      )}
      <section aria-labelledby={contentId} className="space-y-3">
        <h2 id={contentId} className="text-lg font-medium">
          {t("home.content")}
        </h2>
        {content()}
      </section>
    </div>
  );
}
