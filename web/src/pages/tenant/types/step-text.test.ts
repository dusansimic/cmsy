import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { expect, test } from "vitest";
import { ChangeStepKind, ChangeStepSchema } from "@/gen/cmsy/v1/schema_pb";
import { i18n } from "@/i18n";
import { stepText } from "./step-text";

const kinds = Object.values(ChangeStepKind).filter((kind) => kind !== ChangeStepKind.UNSPECIFIED);

test.each(kinds)("has a sentence for step kind %s", (kind) => {
  const text = stepText(i18n.t, create(ChangeStepSchema, { kind, fieldName: "price" }));

  expect(text).not.toBe("Another change.");
  expect(text).toMatch(/^[A-Z].*\.$/);
  expect(text).not.toContain("{{");
});

const step = (init: MessageInitShape<typeof ChangeStepSchema>) =>
  stepText(i18n.t, create(ChangeStepSchema, init));

test("names the field, the new name and the number of entries", () => {
  expect(step({ kind: ChangeStepKind.DELETE_FIELD, fieldName: "price", affectedEntries: 1n })).toBe(
    "Delete the field “price” and its data permanently. 1 entry is affected.",
  );
  expect(
    step({ kind: ChangeStepKind.MAKE_REQUIRED, fieldName: "price", affectedEntries: 12n }),
  ).toBe("Make the field “price” required. 12 entries are affected.");
  expect(step({ kind: ChangeStepKind.RENAME_FIELD, fieldName: "price", newName: "cost" })).toBe(
    "Rename the field “price” to “cost”. Websites that use the old name in the content API stop getting the data.",
  );
  expect(step({ kind: ChangeStepKind.RENAME_TYPE, newName: "goods" })).toContain("“goods”");
  expect(step({ kind: ChangeStepKind.UNSPECIFIED })).toBe("Another change.");
});
