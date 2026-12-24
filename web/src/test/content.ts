import { create } from "@bufbuild/protobuf";
import { Role } from "@/gen/cmsy/v1/types_pb";
import { ContentTypeKind, ContentTypeSchema } from "@/gen/cmsy/v1/schema_pb";
import { anna, loginPage } from "./fixtures";

export const product = create(ContentTypeSchema, {
  id: "0199c000-0000-7000-8000-0000000000a1",
  name: "product",
  label: "Product",
  kind: ContentTypeKind.COLLECTION,
  titleField: "title",
  revision: 3n,
  fields: [
    { id: "f1", name: "title", label: "Title", settings: { case: "text", value: {} } },
    { id: "f2", name: "stock", label: "Stock", settings: { case: "integer", value: {} } },
    { id: "f3", name: "old", label: "Old", hidden: true, settings: { case: "text", value: {} } },
  ],
});

/** A signed-in user of the bakery with a role. */
export function member(role: Role, path: string) {
  return {
    path,
    auth: { getLoginPage: () => loginPage("bakery") },
    profile: {
      getMe: () => ({ user: { ...anna, role }, tenant: { slug: "bakery", name: "The Bakery" } }),
    },
  };
}

export const list = (...types: (typeof product)[]) => ({
  types,
  maxTypes: 30,
  maxFields: 100,
  maxBlockTypes: 50,
});
