import { useQuery } from "@connectrpc/connect-query";
import { keepPreviousData } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Link, useLocation, useNavigate, useSearchParams } from "react-router";
import { useScope } from "@/api/scope-context";
import { DataTable } from "@/components/data-table";
import { Filter, Pager, Search } from "@/components/list-controls";
import { PageHeading } from "@/components/page-heading";
import { EmptyState, LoadError, Loading } from "@/components/query-state";
import { Badge } from "@/components/ui/badge";
import { buttonVariants } from "@/components/ui/button";
import { EntryService, EntrySort, EntryStatus, type EntrySummary } from "@/gen/cmsy/v1/entries_pb";
import { LocaleService } from "@/gen/cmsy/v1/locales_pb";
import type { ContentType } from "@/gen/cmsy/v1/schema_pb";
import { formatAgo, formatDateTime, toDate } from "@/lib/format";
import { stateValue } from "@/lib/location-state";
import { homePath } from "@/lib/paths";
import { StatusBadge, useEntryTitle } from "./entry-status";
import { isTranslatedType } from "./model";

// The values in the address.
const statuses = {
  draft: EntryStatus.DRAFT,
  published: EntryStatus.PUBLISHED,
  changed: EntryStatus.CHANGED,
} as const;

const sorts = {
  "": EntrySort.UNSPECIFIED,
  oldest: EntrySort.UPDATED_ASC,
  title: EntrySort.TITLE_ASC,
  "title-desc": EntrySort.TITLE_DESC,
} as const;

const isKey = <T extends object>(object: T, key: string): key is string & keyof T =>
  Object.hasOwn(object, key);

/** The draft languages of an entry. A published one is marked. */
export function LanguageBadges({ entry }: { entry: EntrySummary }) {
  const { t } = useTranslation();

  if (entry.draftLocales.length === 0) {
    return null;
  }
  return (
    <span className="inline-flex flex-wrap gap-1">
      {entry.draftLocales.map((code) => {
        const published = entry.publishedLocales.includes(code);
        return (
          <Badge key={code} variant={published ? "secondary" : "outline"}>
            {code}
            {published && <span className="sr-only"> ({t("entries.published")})</span>}
            {published && <span aria-hidden="true">✓</span>}
          </Badge>
        );
      })}
    </span>
  );
}

export function EntryList({ type }: { type: ContentType }) {
  const { t } = useTranslation();
  const path = `${homePath(useScope())}/content/${type.name}`;
  const entryTitle = useEntryTitle();
  const navigate = useNavigate();
  const location = useLocation();
  const [params, setParams] = useSearchParams();
  const translated = isTranslatedType(type);
  const locales = useQuery(LocaleService.method.listLocales, {}, { enabled: translated });
  const languages = locales.data?.locales.filter((locale) => !locale.hidden) ?? [];

  const search = (params.get("q") ?? "").slice(0, 200);
  const status = params.get("status") ?? "";
  const sort = params.get("sort") ?? "";
  const locale = params.get("lang") ?? "";
  const page = params.get("page") ?? "";
  // The earlier pages, for "Previous page".
  const earlier = stateValue(location.state, "back");
  const back = Array.isArray(earlier) ? earlier.map(String) : [];

  const list = useQuery(
    EntryService.method.listEntries,
    {
      typeId: type.id,
      search,
      status: isKey(statuses, status) ? statuses[status] : EntryStatus.UNSPECIFIED,
      locale,
      sort: isKey(sorts, sort) ? sorts[sort] : EntrySort.UNSPECIFIED,
      pageToken: page,
    },
    { placeholderData: keepPreviousData },
  );

  /** A change of a filter starts at the first page. */
  const filter = (name: string, value: string, replace = false) => {
    setParams(
      (previous) => {
        const next = new URLSearchParams(previous);
        next.delete("page");
        if (value) {
          next.set(name, value);
        } else {
          next.delete(name);
        }
        return next;
      },
      { replace, preventScrollReset: true },
    );
  };

  const turn = (token: string, tokens: string[]) => {
    const next = new URLSearchParams(params);
    if (token) {
      next.set("page", token);
    } else {
      next.delete("page");
    }
    void navigate({ search: next.toString() }, { state: { back: tokens } });
  };

  const content = () => {
    if (!list.data) {
      return list.isError ? <LoadError error={list.error} onRetry={list.refetch} /> : <Loading />;
    }
    const { entries, nextPageToken } = list.data;
    const filtered = search || status || locale || page;
    return (
      <>
        <p aria-live="polite" className="sr-only">
          {!list.isFetching && t("entries.loaded", { count: entries.length })}
        </p>
        {entries.length === 0 ? (
          <EmptyState
            title={t(filtered ? "entries.noMatchTitle" : "entries.emptyTitle")}
            text={t(filtered ? "entries.noMatchText" : "entries.emptyText")}
          />
        ) : (
          <DataTable
            label={type.label}
            rows={entries}
            rowKey={(entry) => entry.id}
            columns={[
              { header: t("entries.title") },
              { header: t("entries.status") },
              ...(translated ? [{ header: t("entries.languages") }] : []),
              { header: t("entries.changed") },
            ]}
            renderCells={(entry) => {
              const changed = toDate(entry.updatedAt);
              return [
                <Link
                  key="title"
                  to={`${path}/${entry.id}${locale ? `?lang=${encodeURIComponent(locale)}` : ""}`}
                  className="rounded-sm font-medium underline underline-offset-4"
                >
                  {entryTitle(entry)}
                </Link>,
                <StatusBadge key="status" status={entry.status} ready={entry.ready} />,
                ...(translated ? [<LanguageBadges key="languages" entry={entry} />] : []),
                changed && (
                  <span key="changed">
                    <time dateTime={changed.toISOString()} title={formatDateTime(changed)}>
                      {formatAgo(changed)}
                    </time>
                    {entry.updatedByName && (
                      <span className="text-muted-foreground">
                        {" "}
                        {t("entries.changedBy", { name: entry.updatedByName })}
                      </span>
                    )}
                  </span>
                ),
              ];
            }}
          />
        )}
        <Pager
          previous={page !== ""}
          next={nextPageToken !== ""}
          busy={list.isPlaceholderData}
          onPrevious={() => turn(back.at(-1) ?? "", back.slice(0, -1))}
          onNext={() => turn(nextPageToken, [...back, page])}
        />
      </>
    );
  };

  return (
    <div className="space-y-6">
      <PageHeading title={type.label} />
      <Link to={`${path}/new`} className={buttonVariants()}>
        {t("entries.new")}
      </Link>
      <search className="flex flex-wrap items-end gap-3">
        <Search
          label={t("entries.search")}
          value={search}
          onSearch={(text) => filter("q", text, true)}
        />
        <Filter
          label={t("entries.status")}
          value={status}
          onChange={(value) => filter("status", value)}
          options={[
            ["", t("entries.anyStatus")],
            ["draft", t("entryStatus.draft")],
            ["published", t("entryStatus.published")],
            ["changed", t("entryStatus.changed")],
          ]}
        />
        {translated && (
          <Filter
            label={t("entries.language")}
            value={locale}
            onChange={(value) => filter("lang", value)}
            options={[
              ["", t("entries.anyLanguage")],
              ...languages.map(({ code, name }): [string, string] => [code, name]),
            ]}
          />
        )}
        <Filter
          label={t("entries.sort")}
          value={sort}
          onChange={(value) => filter("sort", value)}
          options={[
            ["", t("entries.sortUpdatedDesc")],
            ["oldest", t("entries.sortUpdatedAsc")],
            ["title", t("entries.sortTitleAsc")],
            ["title-desc", t("entries.sortTitleDesc")],
          ]}
        />
      </search>
      {content()}
    </div>
  );
}
