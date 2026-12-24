/**
 * The node of a picture in rich text. The document keeps only the ID of the
 * asset. The address and the alternative text come from the library.
 */
import {
  mergeAttributes,
  Node,
  type NodeViewProps,
  NodeViewWrapper,
  ReactNodeViewRenderer,
} from "@tiptap/react";
import { cn } from "cn";
import { createContext, useContext } from "react";
import { useTranslation } from "react-i18next";
import type { Asset } from "@/gen/cmsy/v1/media_pb";
import { altText, resized } from "../media/asset-kinds";
import { useAssets } from "../media/use-assets";
import { shortId } from "./model";

export const PictureContext = createContext<{
  /** The assets of the entry, by ID. */
  assets: Record<string, Asset>;
  /** The language of the form, for the alternative text. */
  locale: string;
  localeName: string;
}>({ assets: {}, locale: "", localeName: "" });

const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;

function PictureView({ node, selected }: NodeViewProps) {
  const { t } = useTranslation();
  const { assets, locale, localeName } = useContext(PictureContext);
  const id = String(node.attrs.asset);
  const asset = useAssets([id], assets, locale)(id);
  const alt = asset ? altText(asset, locale) : "";

  return (
    <NodeViewWrapper
      data-picture={id}
      className={cn("w-fit max-w-full rounded-md", selected && "ring-2 ring-foreground")}
    >
      {asset && (
        <img
          src={asset.resizable ? resized(asset.url, 640) : asset.url}
          alt={alt}
          // The editor moves the node, not the browser the picture.
          draggable={false}
          className="max-h-80 max-w-full rounded-md bg-muted"
        />
      )}
      <p className="text-xs wrap-anywhere text-muted-foreground">
        {asset?.fileName ?? t("media.unknownAsset", { id: shortId(id) })}
        {asset && locale && !alt && ` · ${t("media.field.noAlt", { language: localeName })}`}
      </p>
    </NodeViewWrapper>
  );
}

export const Picture = Node.create({
  name: "image",
  group: "block",
  atom: true,
  selectable: true,
  addAttributes() {
    return {
      asset: {
        default: null,
        parseHTML: (element) => element.getAttribute("data-asset"),
        renderHTML: (attributes) => ({ "data-asset": String(attributes.asset) }),
      },
    };
  },
  // Only a copy from an editor of this website. Pictures of other sites stay out.
  parseHTML() {
    return [
      {
        tag: "img[data-asset]",
        getAttrs: (element) => (uuid.test(element.getAttribute("data-asset") ?? "") ? null : false),
      },
    ];
  },
  renderHTML({ HTMLAttributes }) {
    return ["img", mergeAttributes(HTMLAttributes)];
  },
  addNodeView() {
    return ReactNodeViewRenderer(PictureView);
  },
});
