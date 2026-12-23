/** The grid of assets with its filters. The library page and the picker use it. */
import { useQuery } from "@connectrpc/connect-query";
import { keepPreviousData } from "@tanstack/react-query";
import { cn } from "cn";
import { Check } from "lucide-react";
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Link } from "react-router";
import { useScope } from "@/api/scope-context";
import { Filter, Pager, Search } from "@/components/list-controls";
import { EmptyState, LoadError, Loading } from "@/components/query-state";
import { Badge } from "@/components/ui/badge";
import { AssetService, AssetSort } from "@/gen/cmsy/v1/assets_pb";
import { type Asset, AssetKind } from "@/gen/cmsy/v1/media_pb";
import { formatSize } from "@/lib/format";
import { homePath } from "@/lib/paths";
import { accepts, assetKinds, kindKey, kindOfKey } from "./asset-kinds";
import { AssetThumb } from "./asset-thumb";
import { useLibraryChanged } from "./use-uploads";

/** The filters and the page of the grid. */
export interface LibraryView {
  search: string;
  /** A key of a kind, or empty for all. */
  kind: string;
  mine: boolean;
  unused: boolean;
  /** "name", or empty for the newest first. */
  sort: string;
  /** The token of the page. */
  page: string;
  /** The tokens of the earlier pages. */
  back: string[];
}

export const firstView: LibraryView = {
  search: "",
  kind: "",
  mine: false,
  unused: false,
  sort: "",
  page: "",
  back: [],
};

export interface Picking {
  selected: string[];
  onPick: (asset: Asset) => void;
}

interface Props {
  view: LibraryView;
  /** With replace, the view before is not kept for "Back". */
  onView: (view: LibraryView, replace?: boolean) => void;
  /** The kinds that can show. Empty means all. */
  kinds?: AssetKind[];
  /** Without it, each asset is a link to its details. */
  picking?: Picking;
}

function Tile({ asset, picking }: { asset: Asset; picking: Picking | undefined }) {
  const { t } = useTranslation();
  const home = homePath(useScope());
  const selected = picking?.selected.includes(asset.id) ?? false;

  const content: ReactNode = (
    <>
      <span className="relative block aspect-square overflow-hidden rounded-lg bg-muted">
        <AssetThumb
          asset={asset}
          sizes="(min-width: 640px) 200px, 45vw"
          className="size-full object-contain"
        />
        {selected && (
          <span
            aria-hidden="true"
            className="absolute top-1 right-1 rounded-full bg-primary p-1 text-primary-foreground"
          >
            <Check className="size-4" />
          </span>
        )}
      </span>
      <span className="mt-2 block text-sm font-medium wrap-anywhere">{asset.fileName}</span>
      <span className="block text-xs text-muted-foreground">
        {t(`media.kind.${kindKey(asset.kind)}`)}
        {" · "}
        {asset.kind === AssetKind.IMAGE && asset.width > 0
          ? `${asset.width} × ${asset.height}`
          : formatSize(Number(asset.size))}
      </span>
      {asset.inUse && (
        <Badge variant="outline" className="mt-1">
          {t("media.inUse")}
        </Badge>
      )}
    </>
  );
  const className = cn(
    "block size-full rounded-xl border p-2 text-left hover:bg-muted/50",
    selected && "border-foreground ring-1 ring-foreground",
  );

  return picking ? (
    <button
      type="button"
      aria-pressed={selected}
      className={className}
      onClick={() => picking.onPick(asset)}
    >
      {content}
    </button>
  ) : (
    <Link to={`${home}/media/${asset.id}`} className={className}>
      {content}
    </Link>
  );
}

export function AssetLibrary({ view, onView, kinds = [], picking }: Props) {
  const { t } = useTranslation();
  const chosen = kindOfKey(view.kind);
  const list = useQuery(
    AssetService.method.listAssets,
    {
      search: view.search,
      kinds: chosen && accepts(kinds, chosen) ? [chosen] : kinds,
      mine: view.mine,
      unused: view.unused,
      sort: view.sort === "name" ? AssetSort.NAME : AssetSort.UNSPECIFIED,
      pageToken: view.page,
    },
    { placeholderData: keepPreviousData },
  );

  // An upload ended, so there can be a new file.
  useLibraryChanged(list.refetch);

  /** A change of a filter starts at the first page. */
  const filter = (values: Partial<LibraryView>, replace = false) =>
    onView({ ...view, ...values, page: "", back: [] }, replace);

  const filtered = view.search || view.kind || view.mine || view.unused || view.page;
  const offered = assetKinds.filter((kind) => accepts(kinds, kind));

  const content = () => {
    if (!list.data) {
      return list.isError ? <LoadError error={list.error} onRetry={list.refetch} /> : <Loading />;
    }
    const { assets, nextPageToken } = list.data;
    return (
      <>
        <p aria-live="polite" className="sr-only">
          {!list.isFetching && t("media.loaded", { count: assets.length })}
        </p>
        {assets.length === 0 ? (
          <EmptyState
            title={t(filtered ? "media.noMatchTitle" : "media.emptyTitle")}
            text={t(filtered ? "media.noMatchText" : "media.emptyText")}
          />
        ) : (
          <ul
            aria-label={t("media.files")}
            className="grid grid-cols-[repeat(auto-fill,minmax(min(9.5rem,100%),1fr))] gap-3"
          >
            {assets.map((asset) => (
              <li key={asset.id} className="min-w-0">
                <Tile asset={asset} picking={picking} />
              </li>
            ))}
          </ul>
        )}
        <Pager
          previous={view.page !== ""}
          next={nextPageToken !== ""}
          busy={list.isPlaceholderData}
          onPrevious={() =>
            onView({ ...view, page: view.back.at(-1) ?? "", back: view.back.slice(0, -1) })
          }
          onNext={() => onView({ ...view, page: nextPageToken, back: [...view.back, view.page] })}
        />
      </>
    );
  };

  const toggle = (name: "mine" | "unused", label: string) => (
    <label className="flex h-8 items-center gap-2 text-sm">
      <input
        type="checkbox"
        className="size-4 accent-primary"
        checked={view[name]}
        onChange={(event) => filter({ [name]: event.target.checked })}
      />
      {label}
    </label>
  );

  return (
    <div className="space-y-4">
      <search className="flex flex-wrap items-end gap-3">
        <Search
          label={t("media.search")}
          value={view.search}
          onSearch={(search) => filter({ search }, true)}
        />
        {offered.length > 1 && (
          <Filter
            label={t("media.kindFilter")}
            value={view.kind}
            onChange={(kind) => filter({ kind })}
            options={[
              ["", t("media.anyKind")],
              ...offered.map((kind): [string, string] => [
                kindKey(kind),
                t(`media.kinds.${kindKey(kind)}`),
              ]),
            ]}
          />
        )}
        <Filter
          label={t("media.sort")}
          value={view.sort}
          onChange={(sort) => filter({ sort })}
          options={[
            ["", t("media.sortNewest")],
            ["name", t("media.sortName")],
          ]}
        />
        {toggle("mine", t("media.mine"))}
        {toggle("unused", t("media.unused"))}
      </search>
      {content()}
    </div>
  );
}
