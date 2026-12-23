import { useInfiniteQuery } from "@connectrpc/connect-query";
import { keepPreviousData } from "@tanstack/react-query";
import { ArrowDown, ArrowUp, ExternalLink, X } from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { useScope } from "@/api/scope-context";
import { ModalDialog, returnFocusTo } from "@/components/dialogs";
import { LoadError } from "@/components/query-state";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { EntryService, type EntrySummary } from "@/gen/cmsy/v1/entries_pb";
import type { ContentType } from "@/gen/cmsy/v1/schema_pb";
import { homePath } from "@/lib/paths";
import { StatusBadge, useEntryTitle } from "./entry-status";
import { shortId } from "./model";

interface DialogProps {
  title: string;
  typeId: string;
  multiple: boolean;
  selected: string[];
  onSelect: (entry: EntrySummary) => void;
  onClose: () => void;
  button: HTMLElement;
}

/** Search for an entry of the target type. */
function ChooseDialog(props: DialogProps) {
  const { title, typeId, multiple, selected, onSelect, onClose, button } = props;
  const { t } = useTranslation();
  const entryTitle = useEntryTitle();
  const id = useId();
  const [text, setText] = useState("");
  const [search, setSearch] = useState("");
  useEffect(() => {
    const timer = setTimeout(() => setSearch(text), 300);
    return () => clearTimeout(timer);
  }, [text]);
  const results = useInfiniteQuery(
    EntryService.method.listEntries,
    { typeId, search, pageToken: "" },
    {
      pageParamKey: "pageToken",
      getNextPageParam: (last) => last.nextPageToken || undefined,
      placeholderData: keepPreviousData,
    },
  );
  const entries = results.data?.pages.flatMap((page) => page.entries);

  return (
    <ModalDialog title={title} onClose={onClose} returnFocus={returnFocusTo(button)}>
      <div className="space-y-3">
        <div className="space-y-2">
          <Label htmlFor={id}>{t("entry.searchEntries")}</Label>
          <Input
            id={id}
            type="search"
            maxLength={200}
            value={text}
            onChange={(event) => setText(event.target.value)}
          />
        </div>
        {results.isError && <LoadError error={results.error} onRetry={results.refetch} />}
        <p aria-live="polite" className="sr-only">
          {entries && t("entry.results", { count: entries.length })}
        </p>
        {entries?.length === 0 && (
          <p className="text-sm text-muted-foreground">{t("entry.noResults")}</p>
        )}
        <ul className="max-h-64 divide-y overflow-y-auto">
          {entries?.map((entry) => {
            const chosen = selected.includes(entry.id);
            return (
              <li key={entry.id}>
                <button
                  type="button"
                  aria-disabled={chosen || undefined}
                  className="flex w-full items-center justify-between gap-2 rounded-md px-2 py-2 text-left text-sm hover:bg-muted aria-disabled:opacity-60"
                  onClick={() => {
                    if (!chosen) {
                      onSelect(entry);
                    }
                  }}
                >
                  <span className="min-w-0 wrap-anywhere">{entryTitle(entry)}</span>
                  <span className="flex shrink-0 items-center gap-2">
                    {chosen && <span className="text-xs">{t("entry.selectedAlready")}</span>}
                    <StatusBadge status={entry.status} />
                  </span>
                </button>
              </li>
            );
          })}
        </ul>
        {results.hasNextPage && (
          <Button
            variant="outline"
            disabled={results.isFetchingNextPage}
            focusableWhenDisabled
            onClick={() => void results.fetchNextPage()}
          >
            {t("entry.moreResults")}
          </Button>
        )}
        <div className="flex justify-end">
          <Button variant="outline" onClick={onClose}>
            {multiple ? t("common.done") : t("common.cancel")}
          </Button>
        </div>
      </div>
    </ModalDialog>
  );
}

interface Props {
  label: string;
  typeId: string;
  multiple: boolean;
  target: ContentType | undefined;
  value: string[];
  related: Record<string, EntrySummary>;
  onSelect: (entry: EntrySummary) => void;
  onChange: (value: string[]) => void;
}

export function RelationControl(props: Props) {
  const { label, typeId, multiple, target, value, related, onSelect, onChange } = props;
  const { t } = useTranslation();
  const home = homePath(useScope());
  const entryTitle = useEntryTitle();
  const [choosing, setChoosing] = useState<HTMLElement>();
  const [announced, setAnnounced] = useState("");
  const add = useRef<HTMLButtonElement>(null);

  const titleOf = (id: string) => {
    const summary = related[id];
    return summary ? entryTitle(summary) : t("entry.unknownEntry", { id: shortId(id) });
  };

  const move = (from: number, to: number) => {
    const next = [...value];
    const [id = ""] = next.splice(from, 1);
    next.splice(to, 0, id);
    setAnnounced(t("entry.moved", { title: titleOf(id), position: to + 1, total: next.length }));
    onChange(next);
  };

  const select = (entry: EntrySummary) => {
    onSelect(entry);
    onChange(multiple ? [...value, entry.id] : [entry.id]);
    if (!multiple) {
      setChoosing(undefined);
    }
  };

  return (
    <div className="space-y-2">
      {value.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t("entry.noneSelected")}</p>
      ) : (
        <ol className="divide-y rounded-lg border">
          {value.map((id, index) => {
            const title = titleOf(id);
            const summary = related[id];
            return (
              <li key={id} className="flex flex-wrap items-center gap-2 px-2 py-1.5">
                <span className="min-w-0 flex-1 basis-40 text-sm wrap-anywhere">{title}</span>
                {summary && <StatusBadge status={summary.status} />}
                <span className="flex shrink-0 gap-1">
                  {target && (
                    <a
                      href={`${home}/content/${target.name}/${id}`}
                      target="_blank"
                      rel="noreferrer"
                      aria-label={t("entry.openEntry", { title })}
                      title={t("entry.openEntry", { title })}
                      className="inline-flex size-7 items-center justify-center rounded-md hover:bg-muted"
                    >
                      <ExternalLink aria-hidden="true" className="size-4" />
                    </a>
                  )}
                  {multiple && (
                    <>
                      <Button
                        variant="ghost"
                        size="icon-sm"
                        aria-label={t("entry.moveUp", { title })}
                        disabled={index === 0}
                        focusableWhenDisabled
                        onClick={() => move(index, index - 1)}
                      >
                        <ArrowUp aria-hidden="true" />
                      </Button>
                      <Button
                        variant="ghost"
                        size="icon-sm"
                        aria-label={t("entry.moveDown", { title })}
                        disabled={index === value.length - 1}
                        focusableWhenDisabled
                        onClick={() => move(index, index + 1)}
                      >
                        <ArrowDown aria-hidden="true" />
                      </Button>
                    </>
                  )}
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    aria-label={t("entry.removeEntry", { title })}
                    onClick={() => {
                      // The row goes away with the focus.
                      add.current?.focus();
                      onChange(value.filter((item) => item !== id));
                    }}
                  >
                    <X aria-hidden="true" />
                  </Button>
                </span>
              </li>
            );
          })}
        </ol>
      )}
      <Button
        ref={add}
        type="button"
        variant="outline"
        size="sm"
        // A long label of a field goes to the next line.
        className="h-auto min-h-7 max-w-full shrink py-1 text-left whitespace-normal"
        onClick={(event) => setChoosing(event.currentTarget)}
      >
        {multiple
          ? t("entry.addEntry", { field: label })
          : value.length > 0
            ? t("entry.changeEntry", { field: label })
            : t("entry.chooseEntry", { field: label })}
      </Button>
      <p aria-live="polite" className="sr-only">
        {announced}
      </p>
      {choosing && (
        <ChooseDialog
          title={t("entry.chooseEntry", { field: label })}
          typeId={typeId}
          multiple={multiple}
          selected={value}
          onSelect={select}
          onClose={() => setChoosing(undefined)}
          button={choosing}
        />
      )}
    </div>
  );
}
