/** Shows a rich text document without the editor, such as to compare versions. */
import type { JsonValue } from "@bufbuild/protobuf";
import { createElement, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import type { Asset } from "@/gen/cmsy/v1/media_pb";
import { AssetThumb } from "../media/asset-thumb";
import { shortId } from "./model";
import { linkAddress, type Node } from "./rich-text";

const blocks: Record<string, string> = {
  paragraph: "p",
  bulletList: "ul",
  orderedList: "ol",
  listItem: "li",
  blockquote: "blockquote",
};
const marks: Record<string, string> = {
  bold: "strong",
  italic: "em",
  strike: "s",
  underline: "u",
  code: "code",
};

function text(node: Node): ReactNode {
  let content: ReactNode = node.text;
  for (const mark of node.marks ?? []) {
    const tag = marks[mark.type ?? ""];
    if (tag) {
      content = createElement(tag, null, content);
    } else if (mark.type === "link") {
      // The address is text, so that the reader can compare it.
      content = (
        <span className="underline">
          {content} ({linkAddress(mark)})
        </span>
      );
    }
  }
  return content;
}

function PictureName({ id, asset }: { id: string; asset: Asset | undefined }) {
  const { t } = useTranslation();

  return (
    <figure className="flex items-center gap-2">
      {asset && (
        <AssetThumb asset={asset} sizes="48px" className="size-12 shrink-0 object-contain" />
      )}
      <figcaption className="min-w-0 wrap-anywhere">
        {asset?.fileName ?? t("media.unknownAsset", { id: shortId(id) })}
      </figcaption>
    </figure>
  );
}

function render(node: Node, key: number, assets: Record<string, Asset>): ReactNode {
  const children = node.content?.map((child, index) => render(child, index, assets));
  switch (node.type ?? "") {
    case "image": {
      const id = String(node.attrs?.asset);
      return <PictureName key={key} id={id} asset={assets[id]} />;
    }
    case "text":
      return <span key={key}>{text(node)}</span>;
    case "hardBreak":
      return <br key={key} />;
    case "horizontalRule":
      return <hr key={key} />;
    case "codeBlock":
      return (
        <pre key={key}>
          <code>{children}</code>
        </pre>
      );
    case "heading":
      return createElement(`h${Number(node.attrs?.level ?? 2)}`, { key }, children);
    default:
      return createElement(blocks[node.type ?? ""] ?? "div", { key }, children);
  }
}

interface Props {
  value: JsonValue;
  /** The assets of the pictures, by ID. */
  assets: Record<string, Asset>;
}

export function RichTextView({ value, assets }: Props) {
  const doc: Node =
    typeof value === "object" && value !== null && !Array.isArray(value) ? value : {};

  return (
    <div className="rich-text">
      {doc.content?.map((node, index) => render(node, index, assets))}
    </div>
  );
}
