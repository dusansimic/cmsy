/** Block types, a page type with a blocks field, and a form of an entry of it. */
import { create } from "@bufbuild/protobuf";
import { ContentTypeKind, ContentTypeSchema } from "@/gen/cmsy/v1/schema_pb";
import { Role } from "@/gen/cmsy/v1/types_pb";
import { asBlocks, type Block } from "@/pages/tenant/entries/blocks";
import { ids } from "./entries";
import { memory, openApp } from "./entry-app";

type Services = Parameters<typeof openApp>[1];
type Assets = Parameters<typeof openApp>[4];

export const typeIds = {
  page: "0199c000-0000-7000-8000-0000000000b9",
  hero: "0199c000-0000-7000-8000-000000000b01",
  card: "0199c000-0000-7000-8000-000000000b02",
  section: "0199c000-0000-7000-8000-000000000b03",
  old: "0199c000-0000-7000-8000-000000000b04",
};

const block = { kind: ContentTypeKind.BLOCK };

export const hero = create(ContentTypeSchema, {
  ...block,
  id: typeIds.hero,
  name: "hero",
  label: "Hero",
  titleField: "heading",
  fields: [
    {
      id: "heading",
      name: "heading",
      label: "Heading",
      required: true,
      settings: { case: "text", value: {} },
    },
    { id: "text", name: "text", label: "Text", settings: { case: "richText", value: {} } },
  ],
});

export const card = create(ContentTypeSchema, {
  ...block,
  id: typeIds.card,
  name: "card",
  label: "Card",
  titleField: "name",
  fields: [{ id: "name", name: "name", label: "Name", settings: { case: "text", value: {} } }],
});

export const section = create(ContentTypeSchema, {
  ...block,
  id: typeIds.section,
  name: "section",
  label: "Section",
  titleField: "title",
  fields: [
    { id: "title", name: "title", label: "Title", settings: { case: "text", value: {} } },
    {
      id: "cards",
      name: "cards",
      label: "Cards",
      settings: { case: "blocks", value: { blockTypeIds: [typeIds.card] } },
    },
  ],
});

export const old = create(ContentTypeSchema, {
  ...block,
  id: typeIds.old,
  name: "old",
  label: "Old banner",
  hidden: true,
  fields: [{ id: "line", name: "line", label: "Line", settings: { case: "text", value: {} } }],
});

export const page = create(ContentTypeSchema, {
  id: typeIds.page,
  name: "page",
  label: "Page",
  kind: ContentTypeKind.COLLECTION,
  titleField: "name",
  fields: [
    { id: "name", name: "name", label: "Name", settings: { case: "text", value: {} } },
    {
      id: "content",
      name: "content",
      label: "Content",
      settings: {
        case: "blocks",
        value: { blockTypeIds: [typeIds.hero, typeIds.section, typeIds.old] },
      },
    },
  ],
});

export const pageTypes = [page, hero, card, section, old];
export const pagePath = `/t/bakery/content/page/${ids.entry}`;

export const stored = (id: string, type: string, data: Block["data"] = {}): Block => ({
  id,
  type,
  data,
});

/** The form of a page with the blocks. */
export function openPage(
  content: Block[] = [],
  services: Services = {},
  assets: Assets = {},
  types = pageTypes,
) {
  const server = memory({
    typeId: typeIds.page,
    draft: { shared: content.length > 0 ? { content } : {}, locales: [] },
  });
  const screen = openApp(pagePath, { ...server.services, ...services }, Role.EDITOR, types, assets);
  /** The blocks that the server has. */
  const saved = (): Block[] => asBlocks(server.draft().shared.content);
  return { server, screen, saved };
}
