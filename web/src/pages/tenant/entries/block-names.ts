/** How texts name a block, for example "Hero “Fresh bread”" or "Card 2". */
import { useCallback } from "react";
import { useTranslation } from "react-i18next";
import type { FieldError } from "@/gen/cmsy/v1/entries_pb";
import type { ContentType, Field } from "@/gen/cmsy/v1/schema_pb";
import { asBlocks, type Block, blockTitle, findBlock, innerLists } from "./blocks";
import { useFieldErrorText } from "./field-error-text";

export function useBlockName(types: ContentType[]) {
  const { t } = useTranslation();

  /** Without a position, the name does not change when the block moves. */
  return useCallback(
    (block: Block, position?: number) => {
      const type = types.find((item) => item.id === block.type);
      const label = type?.label ?? t("blocks.unknownType");
      const title = blockTitle(block, type);
      if (position === undefined) {
        return title ? t("blocks.titled", { type: label, title }) : label;
      }
      return title
        ? t("blocks.numberedTitled", { type: label, position, title })
        : t("blocks.numbered", { type: label, position });
    },
    [types, t],
  );
}

/**
 * The text of a problem of a field: "Title: Enter a value.", and inside blocks
 * "Hero, Title: Enter a value."
 */
export function useProblemText(types: ContentType[]) {
  const errorText = useFieldErrorText();
  const name = useBlockName(types);

  return (problem: FieldError, field: Field | undefined, value: unknown): string => {
    const path = problem.blockId ? findBlock(value, problem.blockId) : undefined;
    if (!path) {
      return `${field?.label}: ${errorText(problem, field)}`;
    }
    let list = asBlocks(value);
    const names = path.map((block) => {
      // A number only tells blocks of one type apart.
      const same = list.filter((item) => item.type === block.type);
      const found = name(block, same.length > 1 ? same.indexOf(block) + 1 : undefined);
      list = innerLists(block).find((inner) => inner.some((item) => path.includes(item))) ?? [];
      return found;
    });
    const inner = types
      .find((type) => type.id === path.at(-1)!.type)
      ?.fields.find((item) => item.id === problem.fieldId);
    const where = [...names, ...(inner ? [inner.label] : [])].join(", ");
    return `${where}: ${errorText(problem, inner ?? field)}`;
  };
}
