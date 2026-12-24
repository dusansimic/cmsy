import { createQueryOptions, useTransport } from "@connectrpc/connect-query";
import { useQueries } from "@tanstack/react-query";
import { AssetService } from "@/gen/cmsy/v1/assets_pb";
import { type Asset, AssetKind } from "@/gen/cmsy/v1/media_pb";
import { altText } from "./asset-kinds";

/**
 * The assets of a value. It asks the server for the ones that the entry does not
 * have, and for pictures without a text: the user can write it in another tab.
 */
export function useAssets(ids: string[], assets: Record<string, Asset>, locale: string) {
  const transport = useTransport();
  const wanted = ids.filter((id) => {
    const asset = assets[id];
    return !asset || (asset.kind === AssetKind.IMAGE && !altText(asset, locale));
  });
  const results = useQueries({
    queries: wanted.map((id) => ({
      ...createQueryOptions(AssetService.method.getAsset, { id }, { transport }),
      retry: false,
    })),
  });

  return (id: string): Asset | undefined => results[wanted.indexOf(id)]?.data?.asset ?? assets[id];
}
