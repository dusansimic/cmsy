/** Shows a rich text document without the editor, such as to compare versions. */
import type { JsonValue } from "@bufbuild/protobuf";
import { createElement, type ReactNode } from "react";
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

function render(node: Node, key: number): ReactNode {
  const children = node.content?.map(render);
  switch (node.type ?? "") {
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

export function RichTextView({ value }: { value: JsonValue }) {
  const doc: Node =
    typeof value === "object" && value !== null && !Array.isArray(value) ? value : {};

  return <div className="rich-text">{doc.content?.map(render)}</div>;
}
