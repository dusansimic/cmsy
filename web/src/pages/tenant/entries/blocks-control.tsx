/**
 * The control of a blocks field: a list of cards. A blocks field inside a block
 * is the same component. Only a form with blocks loads this file.
 */
import { combine } from "@atlaskit/pragmatic-drag-and-drop/utils/combine";
import {
  draggable,
  dropTargetForElements,
  type ElementDropTargetEventBasePayload,
  monitorForElements,
} from "@atlaskit/pragmatic-drag-and-drop/adapter/element-adapter";
import { attachClosestEdge } from "@atlaskit/pragmatic-drag-and-drop-hitbox/closest-edge/attach-closest-edge";
import { extractClosestEdge } from "@atlaskit/pragmatic-drag-and-drop-hitbox/closest-edge/extract-closest-edge";
import type { Edge } from "@atlaskit/pragmatic-drag-and-drop-hitbox/types";
import type { JsonValue } from "@bufbuild/protobuf";
import { cn } from "cn";
import {
  ArrowDown,
  ArrowUp,
  ChevronDown,
  ChevronRight,
  Ellipsis,
  GripVertical,
  Plus,
} from "lucide-react";
import {
  createContext,
  memo,
  useCallback,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { useTranslation } from "react-i18next";
import { useStore } from "zustand";
import { ConfirmDialog, ModalDialog } from "@/components/dialogs";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import type { FieldError } from "@/gen/cmsy/v1/entries_pb";
import type { ContentType, Field } from "@/gen/cmsy/v1/schema_pb";
import { useNoticeStore } from "@/stores/notices";
import { useBlockName } from "./block-names";
import {
  allBlocks,
  asBlocks,
  type Block,
  blockTitle,
  copyable,
  copyBlock,
  findBlock,
  hasContent,
  hidesValues,
  innerLists,
  insertBlock,
  listValue,
  maxBlocks,
  moveBlock,
  newBlock,
  removeBlock,
  setData,
  updateBlock,
  valueKey,
} from "./blocks";
import { getValue } from "./values";
import { BlocksFormContext, openKey, setOpen } from "./blocks-context";
import { isBlockError } from "./entry-store";
import { FieldControl } from "./field-control";
import { blockId, focusWhenReady } from "./focus";

/** From this number of block types, a search helps. */
const manyTypes = 8;
/** A drag this close to the top or the bottom of the window scrolls the page. */
const scrollZone = 80;

export type ChangeBlocks = (change: (blocks: Block[]) => Block[]) => void;

export interface BlocksProps {
  field: Field;
  /** Empty for a field that is not translated. */
  locale: string;
  value: JsonValue | undefined;
  /** The problems of the values inside the blocks. */
  errors?: FieldError[] | undefined;
  /** For a blocks field inside a block: the block, and the list that has it. */
  inner?: { block: string; update: ChangeBlocks } | undefined;
}

/** The blocks field of the entry that the lists belong to. */
const ScopeContext = createContext<{
  locale: string;
  fieldId: string;
  /** The value has the most blocks that it can have, on all levels. */
  full: boolean;
  announce: (text: string) => void;
} | null>(null);

const useBlocksForm = () => useContext(BlocksFormContext)!;
const useScope = () => useContext(ScopeContext)!;

export default function BlocksControl(props: BlocksProps) {
  const { inner } = props;
  return inner ? <InnerList {...props} inner={inner} /> : <OuterList {...props} />;
}

function OuterList({ field, locale, value, errors }: BlocksProps) {
  const { store } = useBlocksForm();
  const [spoken, setSpoken] = useState({ text: "", count: 0 });
  const announce = useCallback(
    (text: string) => setSpoken(({ count }) => ({ text, count: count + 1 })),
    [],
  );
  const full = allBlocks(value).length >= maxBlocks;
  const scope = useMemo(
    () => ({ locale, fieldId: field.id, full, announce }),
    [locale, field.id, full, announce],
  );
  const update = useCallback<ChangeBlocks>(
    (change) =>
      store.updateValue(locale, field.id, (now) => {
        const old = asBlocks(now);
        const next = change(old);
        return next === old ? (now ?? null) : listValue(next);
      }),
    [store, locale, field.id],
  );

  return (
    <ScopeContext value={scope}>
      <BlockList field={field} value={value} errors={errors} update={update} />
      <p aria-live="polite" className="sr-only">
        {/* A new element, so that the same text is announced again. */}
        <span key={spoken.count}>{spoken.text}</span>
      </p>
    </ScopeContext>
  );
}

function InnerList({
  field,
  value,
  errors,
  inner,
}: BlocksProps & { inner: NonNullable<BlocksProps["inner"]> }) {
  const { block, update: updateOuter } = inner;
  const update = useCallback<ChangeBlocks>(
    (change) =>
      updateOuter((blocks) =>
        updateBlock(blocks, block, (item) => {
          const old = asBlocks(item.data[field.id]);
          const next = change(old);
          return next === old ? item : setData(item, field.id, listValue(next) ?? undefined);
        }),
      ),
    [updateOuter, block, field.id],
  );

  return (
    <div className="border-l-2 pl-2 sm:pl-3">
      <BlockList field={field} value={value} errors={errors} update={update} />
    </div>
  );
}

/** The list of the accepted types. */
function TypePicker({
  types,
  onPick,
  onClose,
  returnFocus,
}: {
  types: ContentType[];
  onPick: (type: ContentType) => void;
  onClose: () => void;
  returnFocus: () => HTMLElement | false | null;
}) {
  const { t } = useTranslation();
  const [search, setSearch] = useState("");
  const wanted = search.trim().toLocaleLowerCase();
  const shown = types.filter((type) => type.label.toLocaleLowerCase().includes(wanted));

  return (
    <ModalDialog title={t("blocks.pickTitle")} onClose={onClose} returnFocus={returnFocus}>
      <div className="space-y-3">
        {types.length >= manyTypes && (
          <Input
            type="search"
            aria-label={t("blocks.search")}
            placeholder={t("blocks.search")}
            value={search}
            onChange={(event) => setSearch(event.target.value)}
          />
        )}
        <ul aria-label={t("blocks.types")} className="max-h-72 space-y-1 overflow-y-auto p-1">
          {shown.map((type) => (
            <li key={type.id}>
              <Button
                type="button"
                variant="outline"
                className="h-auto min-h-8 w-full justify-start py-1.5 text-left wrap-anywhere whitespace-normal"
                onClick={() => onPick(type)}
              >
                {type.label}
              </Button>
            </li>
          ))}
        </ul>
        <p aria-live="polite" className="text-sm text-muted-foreground empty:hidden">
          {shown.length === 0 ? t("blocks.noType") : ""}
        </p>
        <div className="flex justify-end">
          <Button type="button" variant="outline" onClick={onClose}>
            {t("common.cancel")}
          </Button>
        </div>
      </div>
    </ModalDialog>
  );
}

interface Actions {
  /** Moves a block one place, and keeps the focus on the button. */
  step: (id: string, by: -1 | 1) => void;
  /** Opens the list of types, or adds the only type at once. */
  add: (index: number, button: HTMLElement) => void;
  duplicate: (id: string) => void;
  remove: (id: string, button: HTMLElement) => void;
}

interface ListProps {
  field: Field;
  value: JsonValue | undefined;
  errors: FieldError[] | undefined;
  update: ChangeBlocks;
}

function BlockList({ field, value, errors, update }: ListProps) {
  const { t } = useTranslation();
  const { ui, types, store } = useBlocksForm();
  const { locale, fieldId, full, announce } = useScope();
  const show = useNoticeStore((state) => state.show);
  const name = useBlockName(types);
  const blocks = asBlocks(value);
  const accepted = field.settings.case === "blocks" ? field.settings.value.blockTypeIds : [];
  const addable = types.filter((type) => accepted.includes(type.id) && !type.hidden);
  const listId = useId();
  const root = useRef<HTMLDivElement>(null);
  const latest = useRef({ blocks, addable });
  // The button that gets the focus after the next change of the list.
  const focusNext = useRef("");
  // Where the focus goes after a removal that the user confirmed.
  const afterRemoval = useRef("");
  // Something else takes the focus, not the menu that closes now.
  const movedRef = useRef(false);
  const [picking, setPicking] = useState<{ index: number; button: HTMLElement }>();
  const [removing, setRemoving] = useState<{
    block: Block;
    button: HTMLElement;
    /** Values that the form does not show are removed too. */
    hidden: boolean;
  }>();

  const find = useCallback(
    (focus: string) => root.current?.querySelector<HTMLElement>(`[data-focus="${focus}"]`),
    [],
  );

  // React moves the elements of the list, and a moved element loses the focus.
  useLayoutEffect(() => {
    latest.current = { blocks, addable };
    if (focusNext.current) {
      find(focusNext.current)?.focus();
      focusNext.current = "";
    }
  });

  /** The first control of a new block, or its head if it has none. */
  const focusNew = useCallback(
    (id: string) => {
      focusWhenReady(() => {
        const head = document.getElementById(blockId(locale, id));
        const body = head?.closest("li")?.querySelector(":scope > [data-body]");
        if (!body) {
          return undefined;
        }
        const first = body.querySelector("[data-field]");
        if (!first) {
          return head;
        }
        // The editor comes after its toolbar, so wait for the text.
        return first.getAttribute("data-field") === "richText"
          ? first.querySelector('[role="textbox"]')
          : (first.querySelector('input:not([type="file"]), textarea, select') ??
              first.querySelector("button"));
      });
    },
    [locale],
  );

  const insert = useCallback(
    (index: number, block: Block, announced: "added" | "duplicated") => {
      const total = latest.current.blocks.length + 1;
      setOpen(ui, [openKey(locale, block.id)], true);
      update((list) => insertBlock(list, index, block));
      announce(t(`blocks.${announced}`, { name: name(block), position: index + 1, total }));
      focusNew(block.id);
    },
    [ui, locale, update, announce, t, name, focusNew],
  );

  const move = useCallback(
    (id: string, to: number) => {
      const list = latest.current.blocks;
      const block = list.find((item) => item.id === id);
      if (!block || to < 0 || to >= list.length || list[to] === block) {
        return;
      }
      update((now) => moveBlock(now, id, to));
      announce(t("blocks.moved", { name: name(block), position: to + 1, total: list.length }));
    },
    [update, announce, t, name],
  );

  const drop = useCallback(
    (id: string) => {
      const list = latest.current.blocks;
      const index = list.findIndex((item) => item.id === id);
      const block = list[index];
      if (!block) {
        return;
      }
      const next = list[index + 1];
      focusNext.current = next ? `toggle/${next.id}` : `add/${listId}`;
      afterRemoval.current = focusNext.current;
      update((now) => removeBlock(now, id));
      announce(
        t("blocks.removed", { name: name(block), position: index + 1, total: list.length - 1 }),
      );
    },
    [update, announce, t, name, listId],
  );

  const actions = useMemo<Actions>(
    () => ({
      step: (id, by) => {
        focusNext.current = `${by < 0 ? "up" : "down"}/${id}`;
        move(id, latest.current.blocks.findIndex((item) => item.id === id) + by);
      },
      add: (index, button) => {
        const [only, second] = latest.current.addable;
        movedRef.current = true;
        if (only && !second) {
          insert(index, newBlock(only.id), "added");
        } else {
          setPicking({ index, button });
        }
      },
      duplicate: (id) => {
        const index = latest.current.blocks.findIndex((item) => item.id === id);
        const block = latest.current.blocks[index];
        if (!block) {
          return;
        }
        const copy = copyBlock(copyable([block], types)[0]!);
        const now = getValue(store.getState().values, locale, fieldId);
        if (allBlocks(now).length + allBlocks([copy]).length > maxBlocks) {
          show(t("fieldError.tooManyBlocks", { limit: maxBlocks }));
          return;
        }
        movedRef.current = true;
        insert(index + 1, copy, "duplicated");
        if (allBlocks([block]).some((item) => hidesValues(item, types))) {
          show(t("entry.hiddenNotCopied"));
        }
      },
      remove: (id, button) => {
        const block = latest.current.blocks.find((item) => item.id === id);
        if (!block) {
          return;
        }
        movedRef.current = true;
        const type = types.find((item) => item.id === block.type);
        // The form does not know which hidden values a stored block has, so it
        // asks for each block that can have some.
        const server = getValue(store.getState().server, locale, fieldId);
        const stored = new Set(allBlocks(server).map((item) => item.id));
        const hidden =
          type?.hidden === true ||
          allBlocks([block]).some((item) => stored.has(item.id) && hidesValues(item, types));
        if (hasContent(block) || !type || hidden) {
          setRemoving({ block, button, hidden });
        } else {
          drop(id);
        }
      },
    }),
    [move, insert, drop, types, store, locale, fieldId, show, t],
  );

  useEffect(
    () =>
      monitorForElements({
        canMonitor: ({ source }) => source.data.list === listId,
        // The browser sends this also while the pointer does not move.
        onDrag: ({ location }) => {
          const y = location.current.input.clientY;
          const over =
            y < scrollZone ? y - scrollZone : Math.max(0, y - (window.innerHeight - scrollZone));
          if (over !== 0) {
            window.scrollBy({ top: over / 4, behavior: "instant" });
          }
        },
        onDrop: ({ source, location }) => {
          const target = location.current.dropTargets.find((item) => item.data.list === listId);
          const list = latest.current.blocks;
          const from = list.findIndex((item) => item.id === source.data.id);
          const over = list.findIndex((item) => item.id === target?.data.id);
          if (!target || from < 0 || over < 0 || from === over) {
            return;
          }
          // The index in the list without the block that moves.
          const to = over + (extractClosestEdge(target.data) === "bottom" ? 1 : 0);
          move(list[from]!.id, to > from ? to - 1 : to);
        },
      }),
    [listId, move],
  );

  const reason =
    addable.length === 0 ? t("blocks.noTypes") : full ? t("blocks.full", { max: maxBlocks }) : "";
  const canAdd = reason === "";

  return (
    <div ref={root} className="min-w-0 space-y-2">
      {blocks.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t("blocks.none")}</p>
      ) : (
        <ol aria-label={field.label} className="space-y-2">
          {blocks.map((block, index) => {
            const own = errors?.filter(
              (error) => error.blockId === block.id || isInside(block, error.blockId),
            );
            return (
              <BlockCard
                key={block.id}
                block={block}
                index={index}
                last={index === blocks.length - 1}
                accepted={accepted.includes(block.type)}
                errors={own?.length ? own : undefined}
                actions={actions}
                movedRef={movedRef}
                update={update}
                listId={listId}
                canAdd={canAdd}
                full={full}
              />
            );
          })}
        </ol>
      )}
      <Button
        type="button"
        variant="outline"
        size="sm"
        className="h-auto min-h-7 max-w-full shrink py-1 text-left whitespace-normal aria-disabled:opacity-50"
        data-focus={`add/${listId}`}
        disabled={!canAdd}
        focusableWhenDisabled
        aria-describedby={reason ? `${listId}-reason` : undefined}
        onClick={(event) => actions.add(latest.current.blocks.length, event.currentTarget)}
      >
        <Plus aria-hidden="true" />
        {t("blocks.add", { field: field.label })}
      </Button>
      {reason && (
        <p id={`${listId}-reason`} className="text-sm text-muted-foreground">
          {reason}
        </p>
      )}
      {picking && (
        <TypePicker
          types={addable}
          onPick={(type) => {
            movedRef.current = true;
            insert(picking.index, newBlock(type.id), "added");
            setPicking(undefined);
          }}
          onClose={() => {
            movedRef.current = false;
            setPicking(undefined);
          }}
          // The new block gets the focus. Without one, the button does.
          returnFocus={() => (movedRef.current ? false : picking.button)}
        />
      )}
      {removing && (
        <ConfirmDialog
          title={t("blocks.removeTitle", { name: name(removing.block) })}
          description={
            types.find((item) => item.id === removing.block.type)?.hidden
              ? t("blocks.removeHidden")
              : t(removing.hidden ? "blocks.removeHiddenValues" : "blocks.removeText")
          }
          confirmLabel={t("blocks.removeConfirm")}
          onConfirm={async () => drop(removing.block.id)}
          onClose={() => setRemoving(undefined)}
          returnFocus={() =>
            latest.current.blocks.some((item) => item.id === removing.block.id)
              ? removing.button
              : (find(afterRemoval.current) ?? document.getElementById("main"))
          }
        />
      )}
    </div>
  );
}

const isInside = (block: Block, id: string) =>
  innerLists(block).some((list) => findBlock(list, id));

interface CardProps {
  block: Block;
  index: number;
  last: boolean;
  /** The field accepts the type of the block. */
  accepted: boolean;
  /** The problems of this block and of the blocks inside it. */
  errors: FieldError[] | undefined;
  actions: Actions;
  movedRef: { current: boolean };
  update: ChangeBlocks;
  listId: string;
  canAdd: boolean;
  full: boolean;
}

const BlockCard = memo(function BlockCard(props: CardProps) {
  const { block, index, last, accepted, errors, actions, movedRef, listId, canAdd, full } = props;
  const { t } = useTranslation();
  const { ui, types, store } = useBlocksForm();
  const { locale } = useScope();
  const name = useBlockName(types);
  const open = useStore(ui, (state) => state.open.has(openKey(locale, block.id)));
  const card = useRef<HTMLLIElement>(null);
  const handle = useRef<HTMLSpanElement>(null);
  const head = useRef<HTMLDivElement>(null);
  const [edge, setEdge] = useState<Edge | null>(null);
  const type = types.find((item) => item.id === block.type);
  const openable = type !== undefined && !type.hidden;
  const title = blockTitle(block, type);
  const numbered = name(block, index + 1);
  const id = blockId(locale, block.id);
  const problem =
    errors &&
    errors.some(
      (error) => error.blockId === block.id && isBlockError(error, types, store.getState().values),
    );

  useEffect(() => {
    const show = ({ self, source }: ElementDropTargetEventBasePayload) =>
      setEdge(source.data.id === block.id ? null : extractClosestEdge(self.data));
    return combine(
      // Only the handle drags, so that text in the block can be selected.
      draggable({
        element: handle.current!,
        getInitialData: () => ({ list: listId, id: block.id }),
        onGenerateDragPreview: ({ nativeSetDragImage }) =>
          nativeSetDragImage?.(head.current!, 16, 16),
      }),
      dropTargetForElements({
        element: card.current!,
        canDrop: ({ source }) => source.data.list === listId,
        getData: ({ input, element }) =>
          attachClosestEdge(
            { list: listId, id: block.id },
            { input, element, allowedEdges: ["top", "bottom"] },
          ),
        onDragEnter: show,
        onDrag: show,
        onDragLeave: () => setEdge(null),
        onDrop: () => setEdge(null),
      }),
    );
  }, [listId, block.id]);

  const label = (
    <span className="min-w-0 flex-1 wrap-anywhere">
      <span className="font-medium">{type?.label ?? t("blocks.unknownType")}</span>
      {title && <span className="text-muted-foreground"> {title}</span>}
    </span>
  );

  return (
    <li ref={card} className="relative rounded-lg border bg-card">
      {edge && (
        <div
          data-testid="drop-line"
          data-edge={edge}
          className={cn(
            "absolute inset-x-0 h-0.5 rounded-full bg-foreground",
            edge === "top" ? "-top-[5px]" : "-bottom-[5px]",
          )}
        />
      )}
      <div ref={head} className="flex items-center gap-1 rounded-lg bg-card p-1.5">
        {/* For the mouse and touch. The keyboard has the buttons to move. */}
        <span
          ref={handle}
          aria-hidden="true"
          data-testid="drag-handle"
          className="flex size-7 shrink-0 cursor-grab touch-none items-center justify-center text-muted-foreground"
        >
          <GripVertical className="size-4" />
        </span>
        {openable ? (
          <button
            type="button"
            id={id}
            data-focus={`toggle/${block.id}`}
            aria-expanded={open}
            className="flex min-h-7 min-w-0 flex-1 items-center gap-1 rounded-md text-left text-sm"
            onClick={() => setOpen(ui, [openKey(locale, block.id)], !open)}
          >
            {open ? (
              <ChevronDown aria-hidden="true" className="size-4 shrink-0" />
            ) : (
              <ChevronRight aria-hidden="true" className="size-4 shrink-0" />
            )}
            {label}
          </button>
        ) : (
          <div
            id={id}
            tabIndex={-1}
            data-focus={`toggle/${block.id}`}
            className="flex min-h-7 min-w-0 flex-1 items-center rounded-md text-sm"
          >
            {label}
          </div>
        )}
        {errors && (
          <Badge variant="destructive">{t("blocks.errors", { count: errors.length })}</Badge>
        )}
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          className="aria-disabled:opacity-50"
          data-focus={`up/${block.id}`}
          aria-label={t("blocks.up", { name: numbered })}
          disabled={index === 0}
          focusableWhenDisabled
          onClick={() => actions.step(block.id, -1)}
        >
          <ArrowUp aria-hidden="true" />
        </Button>
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          className="aria-disabled:opacity-50"
          data-focus={`down/${block.id}`}
          aria-label={t("blocks.down", { name: numbered })}
          disabled={last}
          focusableWhenDisabled
          onClick={() => actions.step(block.id, 1)}
        >
          <ArrowDown aria-hidden="true" />
        </Button>
        <CardMenu
          label={t("blocks.menu", { name: numbered })}
          movedRef={movedRef}
          canAdd={canAdd}
          canCopy={openable && accepted && !full}
          onAddAbove={(button) => actions.add(index, button)}
          onAddBelow={(button) => actions.add(index + 1, button)}
          onDuplicate={() => actions.duplicate(block.id)}
          onRemove={(button) => actions.remove(block.id, button)}
        />
      </div>
      {!openable && (
        <p className="border-t p-3 text-sm text-muted-foreground">
          {t(type ? "blocks.hidden" : "blocks.unknown")}
        </p>
      )}
      {openable && !accepted && (
        <p className="border-t p-3 text-sm text-destructive">{t("blocks.notAccepted")}</p>
      )}
      {problem && (
        <p className="border-t p-3 text-sm text-destructive">{t("fieldError.blockType")}</p>
      )}
      {open && openable && (
        <div data-body className="space-y-5 border-t p-3">
          <BlockBody block={block} type={type} errors={errors} update={props.update} />
        </div>
      )}
    </li>
  );
});

function CardMenu({
  label,
  movedRef,
  canAdd,
  canCopy,
  onAddAbove,
  onAddBelow,
  onDuplicate,
  onRemove,
}: {
  label: string;
  movedRef: { current: boolean };
  canAdd: boolean;
  canCopy: boolean;
  onAddAbove: (button: HTMLElement) => void;
  onAddBelow: (button: HTMLElement) => void;
  onDuplicate: () => void;
  onRemove: (button: HTMLElement) => void;
}) {
  const { t } = useTranslation();
  const trigger = useRef<HTMLButtonElement>(null);

  return (
    <DropdownMenu
      onOpenChange={(open) => {
        if (open) {
          movedRef.current = false;
        }
      }}
    >
      <DropdownMenuTrigger
        ref={trigger}
        render={<Button type="button" variant="ghost" size="icon-sm" aria-label={label} />}
      >
        <Ellipsis aria-hidden="true" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-auto" finalFocus={() => !movedRef.current}>
        <DropdownMenuItem disabled={!canAdd} onClick={() => onAddAbove(trigger.current!)}>
          {t("blocks.addAbove")}
        </DropdownMenuItem>
        <DropdownMenuItem disabled={!canAdd} onClick={() => onAddBelow(trigger.current!)}>
          {t("blocks.addBelow")}
        </DropdownMenuItem>
        <DropdownMenuItem disabled={!canCopy} onClick={onDuplicate}>
          {t("blocks.duplicate")}
        </DropdownMenuItem>
        <DropdownMenuItem variant="destructive" onClick={() => onRemove(trigger.current!)}>
          {t("blocks.remove")}
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

/** The controls of an open block. */
function BlockBody({
  block,
  type,
  errors,
  update,
}: {
  block: Block;
  type: ContentType;
  errors: FieldError[] | undefined;
  update: ChangeBlocks;
}) {
  const { store, uploads, types, tab } = useBlocksForm();
  const { locale, fieldId } = useScope();
  const related = useStore(store, (state) => state.related);
  const assets = useStore(store, (state) => state.assets);
  const waiting = useStore(store, (state) => state.uploads);
  const notTaken = useStore(store, (state) => state.notTaken);
  const versions = useStore(store, (state) => state.versions);
  const { t } = useTranslation();
  const fields = type.fields.filter((field) => !field.hidden);

  if (fields.length === 0) {
    return <p className="text-sm text-muted-foreground">{t("blocks.noFields")}</p>;
  }
  return fields.map((field) => {
    const key = valueKey(locale, fieldId, block.id, field.id);
    const kind = field.settings.case;
    // Like in the form: these controls show the value as it is.
    const keeps = kind === "relation" || kind === "media" || kind === "blocks";
    const version = keeps ? "" : `${versions[key] ?? 0}:${versions[valueKey(locale, "")] ?? 0}`;
    const inside = kind === "blocks" ? errors?.filter((error) => error.blockId !== block.id) : [];
    return (
      <div key={`${field.id}:${kind}:${version}`} data-field={kind}>
        <FieldControl
          field={field}
          locale={locale}
          blockId={block.id}
          value={block.data[field.id]}
          error={errors?.find((item) => item.blockId === block.id && item.fieldId === field.id)}
          blockErrors={inside?.filter((error) => findBlock(block.data[field.id], error.blockId))}
          updateBlocks={update}
          type={type}
          types={types}
          related={related}
          assets={assets}
          formLocale={locale ? { code: locale, name: tab.name } : tab}
          onChange={(value) =>
            update((blocks) =>
              updateBlock(blocks, block.id, (item) => setData(item, field.id, value ?? undefined)),
            )
          }
          onSelect={(summary) => store.addRelated(summary)}
          onSelectAsset={(asset) => store.addAsset(asset)}
          uploads={waiting
            .filter(
              (item) =>
                item.locale === locale &&
                item.fieldId === fieldId &&
                item.block === block.id &&
                item.inner === field.id,
            )
            .map((item) => item.id)}
          notTaken={notTaken}
          onUpload={(files) => {
            const ids = uploads.add(files);
            store.expectUploads(
              locale,
              fieldId,
              ids.map((id, index) => ({ id, name: files[index]!.name })),
              { block: block.id, field: field.id },
            );
            return ids;
          }}
          registerEditor={(insert) => store.registerEditor(key, insert)}
          onRemakeSlug={() => {}}
        />
      </div>
    );
  });
}
