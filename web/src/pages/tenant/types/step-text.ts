import type { TFunction } from "i18next";
import { type ChangeStep, ChangeStepKind } from "@/gen/cmsy/v1/schema_pb";

const keys = {
  [ChangeStepKind.CREATE_TYPE]: "createType",
  [ChangeStepKind.RENAME_TYPE]: "renameType",
  [ChangeStepKind.HIDE_TYPE]: "hideType",
  [ChangeStepKind.SHOW_TYPE]: "showType",
  [ChangeStepKind.MAKE_PUBLIC]: "makePublic",
  [ChangeStepKind.MAKE_PRIVATE]: "makePrivate",
  [ChangeStepKind.CHANGE_TYPE_SETTINGS]: "changeTypeSettings",
  [ChangeStepKind.ADD_FIELD]: "addField",
  [ChangeStepKind.RENAME_FIELD]: "renameField",
  [ChangeStepKind.HIDE_FIELD]: "hideField",
  [ChangeStepKind.SHOW_FIELD]: "showField",
  [ChangeStepKind.DELETE_FIELD]: "deleteField",
  [ChangeStepKind.MAKE_REQUIRED]: "makeRequired",
  [ChangeStepKind.MAKE_OPTIONAL]: "makeOptional",
  [ChangeStepKind.TURN_TRANSLATION_ON]: "translationOn",
  [ChangeStepKind.TURN_TRANSLATION_OFF]: "translationOff",
  [ChangeStepKind.CHANGE_FIELD_KIND]: "changeKind",
  [ChangeStepKind.ADD_UNIQUE]: "addUnique",
  [ChangeStepKind.REMOVE_UNIQUE]: "removeUnique",
  [ChangeStepKind.REMOVE_OPTIONS]: "removeOptions",
  [ChangeStepKind.CHANGE_FIELD_SETTINGS]: "changeFieldSettings",
  [ChangeStepKind.REORDER_FIELDS]: "reorderFields",
} as const;

const byKind: Partial<Record<number, (typeof keys)[keyof typeof keys]>> = keys;

/** What one step of a plan does. */
export function stepText(t: TFunction, step: ChangeStep): string {
  const text = t(`steps.${byKind[step.kind] ?? "unknown"}`, {
    field: step.fieldName,
    name: step.newName,
  });
  const count = Number(step.affectedEntries);
  return count > 0 ? `${text} ${t("steps.entries", { count })}` : text;
}
