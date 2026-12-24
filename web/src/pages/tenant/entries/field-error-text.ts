import { useTranslation } from "react-i18next";
import { type FieldError, FieldErrorKind } from "@/gen/cmsy/v1/entries_pb";
import type { Field } from "@/gen/cmsy/v1/schema_pb";
import { maxBlocks } from "./blocks";

export function useFieldErrorText() {
  const { t } = useTranslation();

  return ({ kind, limit }: FieldError, field: Field | undefined): string => {
    switch (kind) {
      case FieldErrorKind.REQUIRED:
        return field?.settings.case === "blocks"
          ? t("fieldError.requiredBlocks")
          : t("fieldError.required");
      case FieldErrorKind.TOO_LONG:
        if (field?.settings.case === "richText") {
          // The limit is in bytes, not in characters.
          return t("fieldError.richTextTooLarge");
        }
        if (field?.settings.case !== "blocks") {
          return t("fieldError.tooLong", { limit });
        }
        // The server gives the most blocks, or the most bytes of them.
        return Number(limit) > maxBlocks
          ? t("fieldError.blocksTooLarge")
          : t("fieldError.tooManyBlocks", { limit });
      case FieldErrorKind.PATTERN:
        return t("fieldError.pattern");
      case FieldErrorKind.EMAIL:
        return t("fieldError.email");
      case FieldErrorKind.URL:
        return t("fieldError.url");
      case FieldErrorKind.TOO_SMALL:
        return t("fieldError.tooSmall", { limit });
      case FieldErrorKind.TOO_LARGE:
        return t("fieldError.tooLarge", { limit });
      case FieldErrorKind.OPTION:
        return t("fieldError.option");
      case FieldErrorKind.NOT_UNIQUE:
        return t("fieldError.notUnique");
      case FieldErrorKind.TARGET:
        return field?.settings.case === "media"
          ? t("fieldError.targetAsset")
          : t("fieldError.target");
      case FieldErrorKind.ASSET_KIND:
        return t("fieldError.assetKind");
      case FieldErrorKind.BLOCK_TYPE:
        return t("fieldError.blockType");
      case FieldErrorKind.UNSPECIFIED:
      case FieldErrorKind.INVALID:
        // The kind of the field tells what a valid value looks like.
        if (field?.settings.case === "integer") {
          return t("fieldError.integer");
        }
        return field?.settings.case === "decimal"
          ? t("fieldError.decimal")
          : t("fieldError.invalid");
      default:
        // A newer server can have other kinds.
        return t("fieldError.invalid");
    }
  };
}
