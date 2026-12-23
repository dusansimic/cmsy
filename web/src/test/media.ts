/** A media library and uploads that are only in memory. */
import { create, type MessageInitShape, toJson } from "@bufbuild/protobuf";
import { Code, ConnectError, type ServiceImpl } from "@connectrpc/connect";
import { vi } from "vitest";
import {
  type AssetService,
  type ListAssetsRequest,
  type UpdateAssetRequest,
  UploadAnswerSchema,
  type UploadError,
} from "@/gen/cmsy/v1/assets_pb";
import { ErrorReason } from "@/gen/cmsy/v1/errors_pb";
import { type Asset, AssetKind, AssetSchema } from "@/gen/cmsy/v1/media_pb";
import { type UploadRequest, uploadRequest } from "@/pages/tenant/media/upload-request";
import { at } from "./entries";
import { reasonError } from "./fixtures";

export type AssetInit = Exclude<MessageInitShape<typeof AssetSchema>, Asset>;

export const assetIds = {
  bread: "0199c000-0000-7000-8000-0000000000c1",
  oven: "0199c000-0000-7000-8000-0000000000c2",
  menu: "0199c000-0000-7000-8000-0000000000c3",
  film: "0199c000-0000-7000-8000-0000000000c4",
};

/** A grey picture, so that tests load no file. */
export const picture =
  "data:image/svg+xml," +
  encodeURIComponent(
    '<svg xmlns="http://www.w3.org/2000/svg" width="400" height="300"><rect width="400" height="300" fill="#888"/></svg>',
  );

export function assetOf(init: AssetInit = {}): Asset {
  return create(AssetSchema, {
    id: assetIds.bread,
    version: 1,
    revision: 1n,
    kind: AssetKind.IMAGE,
    fileName: "bread.jpg",
    mimeType: "image/jpeg",
    size: 2_400_000n,
    width: 4000,
    height: 3000,
    url: picture,
    focus: { x: 0.5, y: 0.5 },
    createdAt: at,
    createdByName: "Anna",
    mine: true,
    canChange: true,
    ...init,
  });
}

export const bread = assetOf({ altTexts: [{ locale: "en", text: "A loaf of bread" }] });
export const oven = assetOf({ id: assetIds.oven, fileName: "oven.png", mimeType: "image/png" });
export const menu = assetOf({
  id: assetIds.menu,
  fileName: "menu.pdf",
  kind: AssetKind.FILE,
  mimeType: "application/pdf",
  width: 0,
  height: 0,
});
export const film = assetOf({
  id: assetIds.film,
  fileName: "film.mp4",
  kind: AssetKind.VIDEO,
  mimeType: "video/mp4",
  width: 0,
  height: 0,
});

/** Keeps the assets, newest first. */
export function library(...start: Asset[]) {
  let assets = start;
  const listed = vi.fn<(request: ListAssetsRequest) => void>();
  const updated = vi.fn<(request: UpdateAssetRequest) => void>();
  const deleted = vi.fn<(id: string) => void>();
  const find = (id: string) => {
    const found = assets.find((asset) => asset.id === id);
    if (!found) {
      throw new ConnectError("no asset", Code.NotFound);
    }
    return found;
  };
  const set = (id: string, values: Partial<Asset>) => {
    const next = { ...find(id), ...values };
    assets = assets.map((asset) => (asset.id === id ? next : asset));
    return next;
  };

  // A test can replace a method.
  const services: Partial<ServiceImpl<typeof AssetService>> = {
    listAssets: (request) => {
      listed(request);
      return {
        assets: assets.filter(
          (asset) =>
            asset.fileName.includes(request.search) &&
            (request.kinds.length === 0 || request.kinds.includes(asset.kind)),
        ),
      };
    },
    getAsset: (request) => ({ asset: find(request.id) }),
    updateAsset: (request) => {
      updated(request);
      const asset = find(request.id);
      if (request.revision !== asset.revision) {
        throw reasonError(ErrorReason.ASSET_CHANGED);
      }
      const texts = new Map(asset.altTexts.map((alt) => [alt.locale, alt]));
      request.altTexts.forEach((alt) => texts.set(alt.locale, alt));
      return {
        asset: set(request.id, {
          revision: asset.revision + 1n,
          fileName: request.fileName ?? asset.fileName,
          focus: request.focus ?? asset.focus,
          altTexts: [...texts.values()].filter((alt) => alt.text !== ""),
        }),
      };
    },
    deleteAsset: (request) => {
      deleted(request.id);
      if (find(request.id).inUse) {
        throw reasonError(ErrorReason.ASSET_IN_USE);
      }
      assets = assets.filter((asset) => asset.id !== request.id);
      return {};
    },
    listAssetUses: () => ({ uses: [], total: 0n }),
  };

  return {
    services,
    listed,
    updated,
    deleted,
    set,
    find,
    add(asset: Asset) {
      assets = [asset, ...assets];
    },
  };
}

export interface Sent extends UploadRequest {
  /** Answers as the server does after a good upload. */
  done: (asset: Asset) => void;
  /** Answers with an upload error. */
  refuse: (status: number, error: UploadError) => void;
  answer: (status: number, body: string) => void;
  /** The connection breaks. */
  fail: () => void;
}

const json = (init: MessageInitShape<typeof UploadAnswerSchema>) =>
  JSON.stringify(toJson(UploadAnswerSchema, create(UploadAnswerSchema, init)));

/** Replaces the upload request. Each call waits until the test answers it. */
export function fakeUploads() {
  const sent: Sent[] = [];
  vi.spyOn(uploadRequest, "send").mockImplementation(
    (request) =>
      new Promise((resolve, reject) => {
        const answer = (status: number, body: string) => resolve({ status, body });
        request.signal.addEventListener("abort", () => reject(new Error("aborted")));
        sent.push({
          ...request,
          answer,
          done: (asset) => answer(200, json({ asset })),
          refuse: (status, error) => answer(status, json({ error })),
          fail: () => reject(new Error("network")),
        });
      }),
  );
  return sent;
}

export const fileOf = (name: string, type = "image/jpeg", size = 1000) =>
  new File([new Uint8Array(size)], name, { type });
