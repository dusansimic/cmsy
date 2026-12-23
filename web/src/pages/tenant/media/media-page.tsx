import { useTranslation } from "react-i18next";
import { useLocation, useSearchParams } from "react-router";
import { PageHeading } from "@/components/page-heading";
import { stateValue } from "@/lib/location-state";
import { AssetLibrary, type LibraryView } from "./asset-library";
import { UploadList } from "./upload-list";
import { UploadZone } from "./upload-zone";
import { useUploads } from "./use-uploads";

/** The library. All filters and the page are in the address. */
export function MediaPage() {
  const { t } = useTranslation();
  const location = useLocation();
  const [params, setParams] = useSearchParams();
  const { store } = useUploads();
  // The earlier pages, for "Previous page".
  const earlier = stateValue(location.state, "back");

  const view: LibraryView = {
    search: (params.get("q") ?? "").slice(0, 200),
    kind: params.get("kind") ?? "",
    mine: params.get("mine") === "1",
    unused: params.get("unused") === "1",
    sort: params.get("sort") ?? "",
    page: params.get("page") ?? "",
    back: Array.isArray(earlier) ? earlier.map(String) : [],
  };

  const show = (next: LibraryView, replace = false) => {
    const values = {
      q: next.search,
      kind: next.kind,
      mine: next.mine ? "1" : "",
      unused: next.unused ? "1" : "",
      sort: next.sort,
      page: next.page,
    };
    setParams(new URLSearchParams(Object.entries(values).filter(([, value]) => value !== "")), {
      replace,
      state: { back: next.back },
      preventScrollReset: true,
    });
  };

  return (
    <div className="space-y-6">
      <PageHeading title={t("media.title")}>{t("media.lead")}</PageHeading>
      <UploadZone multiple onFiles={(files) => store.add(files)} />
      <UploadList links />
      <AssetLibrary view={view} onView={show} />
    </div>
  );
}
