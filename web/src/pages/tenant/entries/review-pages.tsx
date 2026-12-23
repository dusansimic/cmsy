import { useInfiniteQuery, useQuery } from "@connectrpc/connect-query";
import { type ReactNode, useRef } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { useScope } from "@/api/scope-context";
import { PageHeading } from "@/components/page-heading";
import { EmptyState, LoadError, Loading } from "@/components/query-state";
import { Button } from "@/components/ui/button";
import { EntryService, type ReviewItem } from "@/gen/cmsy/v1/entries_pb";
import { type ContentType, ContentTypeKind, SchemaService } from "@/gen/cmsy/v1/schema_pb";
import { formatDateTime, toDate } from "@/lib/format";
import { homePath } from "@/lib/paths";
import { LanguageBadges } from "./entry-list";
import { StatusBadge, useEntryTitle } from "./entry-status";

function Item({
  item,
  type,
  children,
}: {
  item: ReviewItem;
  type: ContentType | undefined;
  children: ReactNode;
}) {
  const home = homePath(useScope());
  const entryTitle = useEntryTitle();
  const entry = item.entry!;
  // A single type has its form at the address of the type.
  const path =
    type &&
    `${home}/content/${type.name}${type.kind === ContentTypeKind.SINGLE ? "" : `/${entry.id}`}`;

  return (
    <li className="space-y-1 p-3">
      <div className="flex flex-wrap items-center gap-2">
        {path ? (
          <Link
            to={path}
            className="rounded-sm font-medium wrap-anywhere underline underline-offset-4"
          >
            {entryTitle(entry)}
          </Link>
        ) : (
          <span className="font-medium wrap-anywhere">{entryTitle(entry)}</span>
        )}
        <span className="text-sm text-muted-foreground">{type?.label}</span>
        <StatusBadge status={entry.status} />
        <LanguageBadges entry={entry} />
      </div>
      {children}
    </li>
  );
}

interface ListProps {
  title: string;
  lead: string;
  emptyTitle: string;
  emptyText: string;
  query: {
    data?: { pages: { items: ReviewItem[] }[] };
    error: unknown;
    isError: boolean;
    hasNextPage: boolean;
    isFetchingNextPage: boolean;
    isFetchNextPageError: boolean;
    refetch: () => unknown;
    fetchNextPage: () => Promise<{ hasNextPage: boolean }>;
  };
  renderDetails: (item: ReviewItem) => ReactNode;
}

function ReviewList({ title, lead, emptyTitle, emptyText, query, renderDetails }: ListProps) {
  const { t } = useTranslation();
  const types = useQuery(SchemaService.method.listContentTypes);
  const list = useRef<HTMLDivElement>(null);
  const items = query.data?.pages.flatMap((page) => page.items);

  const more = async () => {
    const result = await query.fetchNextPage();
    // The button goes away after the last page.
    if (!result.hasNextPage) {
      list.current?.focus();
    }
  };

  const content = () => {
    if (!items || !types.data) {
      const failed = query.isError ? query : types.isError ? types : undefined;
      return failed ? <LoadError error={failed.error} onRetry={failed.refetch} /> : <Loading />;
    }
    if (items.length === 0) {
      return <EmptyState title={emptyTitle} text={emptyText} />;
    }
    return (
      <>
        <div ref={list} tabIndex={-1} className="rounded-lg">
          <ul aria-label={title} className="divide-y rounded-lg border">
            {items.map((item) => (
              <Item
                key={item.entry!.id}
                item={item}
                type={types.data.types.find((type) => type.id === item.entry!.typeId)}
              >
                {renderDetails(item)}
              </Item>
            ))}
          </ul>
        </div>
        <p aria-live="polite" className="sr-only">
          {t("queue.loaded", { count: items.length })}
        </p>
        {query.isFetchNextPageError && <LoadError error={query.error} onRetry={more} />}
        {query.hasNextPage && (
          <Button
            variant="outline"
            disabled={query.isFetchingNextPage}
            focusableWhenDisabled
            onClick={() => void more()}
          >
            {t("queue.more")}
          </Button>
        )}
      </>
    );
  };

  return (
    <div className="space-y-6">
      <PageHeading title={title}>{lead}</PageHeading>
      {content()}
    </div>
  );
}

const paging = {
  pageParamKey: "pageToken",
  getNextPageParam: (last: { nextPageToken: string }) => last.nextPageToken || undefined,
} as const;

export function ReviewPage() {
  const { t } = useTranslation();
  const query = useInfiniteQuery(EntryService.method.listReady, { pageToken: "" }, paging);

  return (
    <ReviewList
      title={t("queue.readyTitle")}
      lead={t("queue.readyLead")}
      emptyTitle={t("queue.readyEmptyTitle")}
      emptyText={t("queue.readyEmptyText")}
      query={query}
      renderDetails={(item) => {
        const date = toDate(item.readyAt);
        return (
          <p className="text-sm text-muted-foreground">
            {t("queue.markedBy", {
              name: item.readyByName || t("queue.someone"),
              time: date ? formatDateTime(date) : "",
            })}
          </p>
        );
      }}
    />
  );
}

export function SentBackPage() {
  const { t } = useTranslation();
  const query = useInfiniteQuery(EntryService.method.listSentBack, { pageToken: "" }, paging);

  return (
    <ReviewList
      title={t("queue.sentBackTitle")}
      lead={t("queue.sentBackLead")}
      emptyTitle={t("queue.sentBackEmptyTitle")}
      emptyText={t("queue.sentBackEmptyText")}
      query={query}
      renderDetails={(item) => {
        const date = toDate(item.noteAt);
        return (
          <div className="space-y-1 text-sm">
            <p className="text-muted-foreground">
              {t("queue.sentBy", {
                name: item.noteByName || t("queue.someone"),
                time: date ? formatDateTime(date) : "",
              })}
            </p>
            <p className="whitespace-pre-wrap wrap-anywhere">{item.note}</p>
          </div>
        );
      }}
    />
  );
}
