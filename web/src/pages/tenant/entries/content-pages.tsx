/**
 * The pages of one content type: the list of a collection, and the form of an
 * entry. A form keeps its state until the user goes to another entry.
 */
import { createQueryOptions, useMutation, useQuery, useTransport } from "@connectrpc/connect-query";
import { Code, ConnectError } from "@connectrpc/connect";
import { useQuery as useAnyQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Link, Navigate, useLocation, useParams } from "react-router";
import { useScope } from "@/api/scope-context";
import { PageHeading } from "@/components/page-heading";
import { LoadError, Loading } from "@/components/query-state";
import { buttonVariants } from "@/components/ui/button";
import { type Entry, EntryService } from "@/gen/cmsy/v1/entries_pb";
import { LocaleService } from "@/gen/cmsy/v1/locales_pb";
import { type ContentType, ContentTypeKind, SchemaService } from "@/gen/cmsy/v1/schema_pb";
import { stateValue } from "@/lib/location-state";
import { homePath } from "@/lib/paths";
import { useNoticeStore } from "@/stores/notices";
import { useMe } from "../../shared/me";
import { EntryForm } from "./entry-form";
import { EntryList } from "./entry-list";
import { createEntryStore, type EntryStore, type Notice } from "./entry-store";
import { loadControls } from "./field-control";
import { readUnsaved, type UnsavedKey } from "./unsaved";
import { toVersion } from "./values";

function Unknown({ title, text }: { title: string; text: string }) {
  const { t } = useTranslation();
  const home = homePath(useScope());

  return (
    <div className="space-y-6">
      <PageHeading title={title}>{text}</PageHeading>
      <Link to={home} className={buttonVariants()}>
        {t("entries.backHome")}
      </Link>
    </div>
  );
}

function required<T>(value: T | undefined): T {
  if (value === undefined) {
    throw new ConnectError("the answer is empty", Code.Internal);
  }
  return value;
}

interface Opened {
  store: EntryStore;
  /** What to tell if edits that were not saved came back. */
  restored: ReturnType<EntryStore["restore"]> | undefined;
  /** Where edits are kept, without the entry. */
  unsavedKey: Omit<UnsavedKey, "entry">;
}

/** The content type of an address. A block type has no entries. */
const findType = (types: ContentType[] | undefined, name: string) =>
  types?.find((item) => item.name === name && !item.hidden && item.kind !== ContentTypeKind.BLOCK);

/** Loads the type, the languages and the entry, and then keeps them. */
function EntryLoader({ typeName, entryParam }: { typeName: string; entryParam?: string }) {
  const { t } = useTranslation();
  const home = homePath(useScope());
  const transport = useTransport();
  const queryClient = useQueryClient();
  const show = useNoticeStore((state) => state.show);
  const { user, tenant } = useMe();
  const [opened, setOpened] = useState<Opened>();

  const types = useQuery(SchemaService.method.listContentTypes);
  const locales = useQuery(LocaleService.method.listLocales);
  const type = findType(types.data?.types, typeName);
  const single = type?.kind === ContentTypeKind.SINGLE;
  const wanted = entryParam !== "new";
  const entry = useQuery(
    EntryService.method.getEntry,
    {
      entry: single
        ? { case: "singleTypeId", value: type.id }
        : { case: "id", value: entryParam ?? "" },
    },
    { enabled: !opened && type !== undefined && wanted, gcTime: 0 },
  );
  // After an error the form opens too, and the control shows the problem.
  const controls = useAnyQuery({
    queryKey: ["entry-controls", type?.id, type?.revision.toString()],
    queryFn: () => loadControls(type!, types.data!.types),
    enabled: type !== undefined,
    retry: false,
  });
  const create = useMutation(EntryService.method.createEntry);
  const save = useMutation(EntryService.method.saveEntry);

  const open = (found: ContentType, current: Entry | undefined): Opened => {
    const get = async (id: string | undefined) => {
      const options = createQueryOptions(
        EntryService.method.getEntry,
        {
          entry: id ? { case: "id", value: id } : { case: "singleTypeId", value: found.id },
        },
        { transport },
      );
      return required((await queryClient.fetchQuery({ ...options, staleTime: 0 })).entry);
    };
    const context = async () => {
      const [list, languages] = await Promise.all([
        queryClient.fetchQuery({
          ...createQueryOptions(SchemaService.method.listContentTypes, {}, { transport }),
          staleTime: 0,
        }),
        queryClient.fetchQuery({
          ...createQueryOptions(LocaleService.method.listLocales, {}, { transport }),
          staleTime: 0,
        }),
      ]);
      const next = list.types.find((item) => item.id === found.id && !item.hidden);
      return (
        next && {
          type: next,
          types: list.types,
          locales: languages.locales.filter((item) => !item.hidden),
        }
      );
    };
    const store = createEntryStore({
      context: {
        type: found,
        types: types.data!.types,
        locales: locales.data!.locales.filter((item) => !item.hidden),
      },
      entry: current,
      notify: (notice: Notice) => show(t(`entry.${notice}`)),
      api: {
        create: async (id, values) =>
          required(
            (await create.mutateAsync({ id, typeId: found.id, values: toVersion(values) })).entry,
          ),
        save: async (id, revision, changes) =>
          required(
            (
              await save.mutateAsync({
                id,
                revision,
                changes: toVersion(changes),
                removeLocales: changes.removed,
              })
            ).entry,
          ),
        get,
        context,
      },
    });
    const unsavedKey = { tenant: tenant?.slug ?? "", user: user?.id ?? "", type: found.id };
    const unsaved = readUnsaved({
      ...unsavedKey,
      entry: found.kind === ContentTypeKind.SINGLE ? "" : (current?.id ?? ""),
    });
    return { store, restored: unsaved && store.restore(unsaved), unsavedKey };
  };

  // Old data of the cache has an old revision, so wait for the new requests.
  const fresh = types.isFetchedAfterMount && locales.isFetchedAfterMount;
  const missing = entry.isError && ConnectError.from(entry.error).code === Code.NotFound;
  const loaded =
    wanted && !(single && missing) ? entry.data?.entry && entry.isFetchedAfterMount : true;
  const usable = type && !(single && entryParam !== undefined);
  if (!opened && fresh && locales.data && usable && loaded && !controls.isPending) {
    const current = wanted ? entry.data?.entry : undefined;
    // An ID of another type is not an entry of this list.
    if (!current || current.typeId === type.id) {
      setOpened(open(type, current));
    }
  }

  if (opened) {
    return (
      <EntryForm
        store={opened.store}
        types={types.data?.types ?? []}
        typeName={opened.store.getState().context.type.name}
        entryParam={entryParam}
        unsavedKey={opened.unsavedKey}
        restored={opened.restored}
      />
    );
  }
  for (const query of [types, locales]) {
    if (query.isError && !query.isFetching) {
      return <LoadError error={query.error} onRetry={query.refetch} />;
    }
  }
  if (types.data && types.isFetchedAfterMount && !type) {
    return <Unknown title={t("entries.unknownTypeTitle")} text={t("entries.unknownTypeText")} />;
  }
  // A single type has its form at the address of the type.
  if (single && entryParam !== undefined) {
    return <Navigate to={`${home}/content/${typeName}`} replace />;
  }
  if (entry.isError && !entry.isFetching) {
    const code = ConnectError.from(entry.error).code;
    if (code === Code.NotFound || code === Code.InvalidArgument) {
      return <Unknown title={t("entries.unknownTitle")} text={t("entries.unknownText")} />;
    }
    return <LoadError error={entry.error} onRetry={entry.refetch} />;
  }
  if (type && entry.data?.entry && entry.data.entry.typeId !== type.id) {
    return <Unknown title={t("entries.unknownTitle")} text={t("entries.unknownText")} />;
  }
  return <Loading />;
}

/** The list of a collection, or the form of a single type. */
function TypeContent({ typeName }: { typeName: string }) {
  const { t } = useTranslation();
  const types = useQuery(SchemaService.method.listContentTypes);
  const found = findType(types.data?.types, typeName);
  // The page stays if the type changes while the user works.
  const [first, setFirst] = useState<ContentType>();
  if (!first && found && types.isFetchedAfterMount) {
    setFirst(found);
  }
  const type = first ?? found;

  if (type) {
    return type.kind === ContentTypeKind.SINGLE ? (
      <EntryLoader typeName={typeName} />
    ) : (
      <EntryList type={found ?? type} />
    );
  }
  if (types.isError && !types.isFetching) {
    return <LoadError error={types.error} onRetry={types.refetch} />;
  }
  if (types.isFetching || !types.data) {
    return <Loading />;
  }
  return <Unknown title={t("entries.unknownTypeTitle")} text={t("entries.unknownTypeText")} />;
}

export function ContentPage() {
  const { type = "" } = useParams();
  return <TypeContent key={type} typeName={type} />;
}

export function EntryPage() {
  const { type = "", entry = "" } = useParams();
  const location = useLocation();
  const created = stateValue(location.state, "created");
  const [session, setSession] = useState({ type, entry, key: 0 });

  if (session.type !== type || session.entry !== entry) {
    // A new entry got its ID: the same form stays.
    const same = session.type === type && session.entry === "new" && created === entry;
    setSession({ type, entry, key: same ? session.key : session.key + 1 });
  }

  return <EntryLoader key={session.key} typeName={type} entryParam={entry} />;
}
