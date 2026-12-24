/** The forms of the data of the content API that a website sees. */

/** A relation: the ID and the type of another entry. */
export interface CmsyRelation {
  id: string;
  type: string;
}

/** A file of the media library. */
export interface CmsyFile {
  id: string;
  url: string;
  kind: "image" | "video" | "audio" | "file";
  file_name: string;
  mime_type: string;
  size: number;
  width: number | null;
  height: number | null;
  /** The server can make smaller pictures of the file. */
  resizable: boolean;
  placeholder: string;
  /** The most important point of a picture: 0,0 is the top left and 1,1 the bottom right. */
  focus: { x: number; y: number };
  alt: string;
}

/** One block of a blocks field. */
export interface CmsyBlock<TType extends string = string, TData = Record<string, unknown>> {
  id: string;
  type: TType;
  data: TData;
}

/** The data of an entry: its fields and the values that cmsy adds. */
export type CmsyEntry<TFields = Record<string, unknown>> = TFields & {
  /** The first publishing. It can be null only for a draft. */
  published_at: string | null;
  updated_at: string;
  /** null for a type without languages. */
  locale: string | null;
  /** Only drafts have it. */
  status?: "draft" | "published" | "changed";
};

/** An entry that `include` put in the place of a relation. */
export type CmsyIncluded<TFields = Record<string, unknown>> = CmsyRelation & CmsyEntry<TFields>;

export type CmsyWebhookEvent =
  | {
      type: "entry.published" | "entry.unpublished" | "entry.deleted";
      at: string;
      entry: CmsyRelation;
      /** Empty for a type without languages. */
      locales: string[];
    }
  | { type: "asset.changed"; at: string; asset: { id: string } }
  | { type: "schema.changed"; at: string };

/** The body of a webhook request. */
export interface Webhook {
  type: "content.changed" | "webhook.test";
  timestamp: string;
  data: {
    tenant: string;
    events: CmsyWebhookEvent[];
    /** There were more events. Read all content again. */
    truncated: boolean;
  };
}
