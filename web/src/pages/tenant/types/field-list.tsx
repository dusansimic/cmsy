import { cn } from "cn";
import { ArrowDown, ArrowUp } from "lucide-react";
import { useId, useLayoutEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { returnFocusTo } from "@/components/dialogs";
import { EmptyState } from "@/components/query-state";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import type { ContentType } from "@/gen/cmsy/v1/schema_pb";
import { FieldDialog } from "./field-dialog";
import {
  type Editor,
  fieldChanged,
  type FieldState,
  fromType,
  titleField,
  type TypeAction,
} from "./type-state";

interface Props {
  editor: Editor;
  dispatch: (action: TypeAction) => void;
  types: ContentType[];
  maxFields: number;
  isAdmin: boolean;
}

export function FieldList({ editor, dispatch, types, maxFields, isAdmin }: Props) {
  const { t } = useTranslation();
  const id = useId();
  const root = useRef<HTMLElement>(null);
  // The element that gets the focus after the next change of the list.
  const focusNext = useRef("");
  const [moved, setMoved] = useState("");
  const [open, setOpen] = useState<{ field?: FieldState; button: HTMLElement }>();
  const { edit, saved } = editor;
  const savedFields = new Map(fromType(saved).fields.map((field) => [field.key, field]));
  const titleKey = titleField(edit)?.key;
  const full = edit.fields.filter((field) => !field.deleted).length >= maxFields;

  // React moves the elements of the list, and a moved element loses the focus.
  useLayoutEffect(() => {
    if (focusNext.current) {
      root.current?.querySelector<HTMLElement>(`[data-focus="${focusNext.current}"]`)?.focus();
      focusNext.current = "";
    }
  });

  const move = (field: FieldState, index: number, by: -1 | 1) => {
    focusNext.current = `${by < 0 ? "up" : "down"}/${field.key}`;
    dispatch({ type: "moveField", key: field.key, by });
    setMoved(
      t("fieldList.moved", {
        field: field.label,
        position: index + by + 1,
        total: edit.fields.length,
      }),
    );
  };

  const row = (field: FieldState, index: number) => {
    const original = savedFields.get(field.key);
    const label = field.label;
    const badges = [
      field.required && !field.hidden && t("fieldList.required"),
      field.translated && t("fieldList.translated"),
      field.hidden && t("fieldList.hidden"),
      (field.kind === "slug" || (field.kind === "text" && field.unique)) && t("fieldList.unique"),
      field.key === titleKey && t("fieldList.title"),
    ].filter((badge) => badge !== false);

    return (
      <li
        key={field.key}
        className={cn(
          "flex flex-wrap items-center justify-between gap-2 p-3",
          (field.hidden || field.deleted) && "bg-muted/50",
        )}
      >
        <div className="min-w-0 space-y-1">
          <p className="wrap-anywhere">
            <span className={cn("font-medium", field.deleted && "line-through")}>{label}</span>{" "}
            <code className="text-sm text-muted-foreground">{field.name}</code>
          </p>
          <div className="flex flex-wrap items-center gap-1">
            <span className="mr-1 text-sm text-muted-foreground">
              {t(`fieldKinds.${field.kind}.name`)}
            </span>
            {badges.map((badge) => (
              <Badge key={badge} variant="outline">
                {badge}
              </Badge>
            ))}
            {field.deleted && <Badge variant="destructive">{t("fieldList.toDelete")}</Badge>}
            {!field.deleted && !original && <Badge>{t("fieldList.new")}</Badge>}
            {!field.deleted && original && fieldChanged(field, original) && (
              <Badge variant="secondary">{t("fieldList.changed")}</Badge>
            )}
          </div>
          {isAdmin && field.hidden && !field.deleted && original && !original.hidden && (
            <p className="text-sm text-muted-foreground">{t("fieldList.deleteLater")}</p>
          )}
        </div>
        <div className="ml-auto flex flex-wrap items-center justify-end gap-1">
          <Button
            variant="ghost"
            size="icon-sm"
            className="aria-disabled:opacity-50"
            data-focus={`up/${field.key}`}
            aria-label={t("fieldList.up", { field: label })}
            disabled={index === 0}
            focusableWhenDisabled
            onClick={() => move(field, index, -1)}
          >
            <ArrowUp aria-hidden="true" />
          </Button>
          <Button
            variant="ghost"
            size="icon-sm"
            className="aria-disabled:opacity-50"
            data-focus={`down/${field.key}`}
            aria-label={t("fieldList.down", { field: label })}
            disabled={index === edit.fields.length - 1}
            focusableWhenDisabled
            onClick={() => move(field, index, 1)}
          >
            <ArrowDown aria-hidden="true" />
          </Button>
          {field.deleted ? (
            <Button
              variant="outline"
              size="sm"
              data-focus={`undo/${field.key}`}
              aria-label={t("fieldList.undoName", { field: label })}
              onClick={() => {
                focusNext.current = `delete/${field.key}`;
                dispatch({ type: "deleteField", key: field.key, deleted: false });
              }}
            >
              {t("fieldList.undo")}
            </Button>
          ) : (
            <>
              <Button
                variant="outline"
                size="sm"
                data-focus={`edit/${field.key}`}
                aria-label={t("fieldList.editName", { field: label })}
                onClick={(event) => setOpen({ field, button: event.currentTarget })}
              >
                {t("fieldList.edit")}
              </Button>
              {original ? (
                <Button
                  variant="outline"
                  size="sm"
                  aria-label={
                    field.hidden
                      ? t("fieldList.showName", { field: label })
                      : t("fieldList.hideName", { field: label })
                  }
                  onClick={() =>
                    dispatch({ type: "hideField", key: field.key, hidden: !field.hidden })
                  }
                >
                  {field.hidden ? t("fieldList.show") : t("fieldList.hide")}
                </Button>
              ) : (
                <Button
                  variant="outline"
                  size="sm"
                  aria-label={t("fieldList.removeName", { field: label })}
                  onClick={() => {
                    focusNext.current = "add";
                    dispatch({ type: "removeField", key: field.key });
                  }}
                >
                  {t("fieldList.remove")}
                </Button>
              )}
              {isAdmin && field.hidden && original?.hidden && (
                <Button
                  variant="destructive"
                  size="sm"
                  data-focus={`delete/${field.key}`}
                  aria-label={t("fieldList.deleteName", { field: label })}
                  onClick={() => {
                    focusNext.current = `undo/${field.key}`;
                    dispatch({ type: "deleteField", key: field.key, deleted: true });
                  }}
                >
                  {t("fieldList.delete")}
                </Button>
              )}
            </>
          )}
        </div>
      </li>
    );
  };

  return (
    <section ref={root} aria-labelledby={id} className="space-y-3">
      <h2 id={id} className="text-lg font-medium">
        {t("fieldList.heading")}
      </h2>
      {edit.fields.length === 0 ? (
        <EmptyState title={t("fieldList.emptyTitle")} text={t("fieldList.emptyText")} />
      ) : (
        <ol aria-labelledby={id} className="divide-y overflow-hidden rounded-lg border">
          {edit.fields.map(row)}
        </ol>
      )}
      <p aria-live="polite" className="sr-only">
        {moved}
      </p>
      <Button
        variant="outline"
        className="aria-disabled:opacity-50"
        data-focus="add"
        disabled={full}
        focusableWhenDisabled
        aria-describedby={full ? `${id}-limit` : undefined}
        onClick={(event) => setOpen({ button: event.currentTarget })}
      >
        {t("fieldList.add")}
      </Button>
      {full && (
        <p id={`${id}-limit`} className="text-sm text-muted-foreground">
          {t("fieldList.limit", { max: maxFields })}
        </p>
      )}
      {open && (
        <FieldDialog
          field={open.field}
          saved={open.field && savedFields.get(open.field.key)}
          fields={edit.fields}
          types={types}
          type={{ id: edit.id, kind: edit.kind }}
          newType={!saved}
          onSave={(field) => {
            dispatch({ type: "saveField", field });
            setOpen(undefined);
          }}
          onClose={() => setOpen(undefined)}
          returnFocus={returnFocusTo(open.button)}
        />
      )}
    </section>
  );
}
