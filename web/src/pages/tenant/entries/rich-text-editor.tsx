/** The editor of rich text. Only a form with such a field loads this file. */
import type { JsonValue } from "@bufbuild/protobuf";
import { Toolbar } from "@base-ui/react/toolbar";
import { NodeSelection } from "@tiptap/pm/state";
import { type Editor, EditorContent, useEditor, useEditorState } from "@tiptap/react";
import { StarterKit } from "@tiptap/starter-kit";
import {
  Bold,
  Code,
  CornerDownLeft,
  ExternalLink,
  Heading2,
  Heading3,
  Heading4,
  Image as ImageIcon,
  Italic,
  Link as LinkIcon,
  List,
  ListOrdered,
  type LucideIcon,
  Minus,
  Pilcrow,
  Redo2,
  SquareCode,
  Strikethrough,
  TextQuote,
  Underline,
  Undo2,
} from "lucide-react";
import { type MouseEvent, useCallback, useEffect, useId, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { useScope } from "@/api/scope-context";
import { DialogButtons, ModalDialog } from "@/components/dialogs";
import { buttonVariants, Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { type Asset, AssetKind } from "@/gen/cmsy/v1/media_pb";
import { homePath } from "@/lib/paths";
import { AssetPicker } from "../media/asset-picker";
import { UploadList } from "../media/upload-list";
import type { InsertPicture, NotTaken } from "./entry-store";
import { Picture, PictureContext } from "./picture";
import { cleanDoc, isAllowedLink } from "./rich-text";

const extensions = [
  StarterKit.configure({
    heading: { levels: [2, 3, 4] },
    link: {
      openOnClick: false,
      autolink: false,
      HTMLAttributes: { target: null, rel: null, class: null },
      // Pasted links with other addresses are not links.
      isAllowedUri: (url) => isAllowedLink(url),
    },
    // It adds a paragraph by itself, which would look like an edit of the user.
    trailingNode: false,
  }),
  Picture,
];

/** A click with the mouse goes back to the text. The keyboard stays in the toolbar. */
const run = (editor: Editor, event: MouseEvent) =>
  event.detail === 0 ? editor.chain() : editor.chain().focus();

type Command =
  | "bold"
  | "italic"
  | "underline"
  | "strike"
  | "code"
  | "paragraph"
  | "heading2"
  | "heading3"
  | "heading4"
  | "bulletList"
  | "orderedList"
  | "blockquote"
  | "codeBlock"
  | "rule"
  | "hardBreak"
  | "undo"
  | "redo";

interface Item {
  name: Command;
  icon: LucideIcon;
  /** Set for a button that shows if the format is on. */
  active?: (editor: Editor) => boolean;
  enabled?: (editor: Editor) => boolean;
  run: (chain: ReturnType<Editor["chain"]>) => ReturnType<Editor["chain"]>;
}

const heading = (level: 2 | 3 | 4, icon: LucideIcon): Item => ({
  name: `heading${level}`,
  icon,
  active: (editor) => editor.isActive("heading", { level }),
  run: (chain) => chain.toggleHeading({ level }),
});

const groups: Item[][] = [
  [
    { name: "bold", icon: Bold, active: (e) => e.isActive("bold"), run: (c) => c.toggleBold() },
    {
      name: "italic",
      icon: Italic,
      active: (e) => e.isActive("italic"),
      run: (c) => c.toggleItalic(),
    },
    {
      name: "underline",
      icon: Underline,
      active: (e) => e.isActive("underline"),
      run: (c) => c.toggleUnderline(),
    },
    {
      name: "strike",
      icon: Strikethrough,
      active: (e) => e.isActive("strike"),
      run: (c) => c.toggleStrike(),
    },
    { name: "code", icon: Code, active: (e) => e.isActive("code"), run: (c) => c.toggleCode() },
  ],
  [
    {
      name: "paragraph",
      icon: Pilcrow,
      active: (e) => e.isActive("paragraph"),
      run: (c) => c.setParagraph(),
    },
    heading(2, Heading2),
    heading(3, Heading3),
    heading(4, Heading4),
  ],
  [
    {
      name: "bulletList",
      icon: List,
      active: (e) => e.isActive("bulletList"),
      run: (c) => c.toggleBulletList(),
    },
    {
      name: "orderedList",
      icon: ListOrdered,
      active: (e) => e.isActive("orderedList"),
      run: (c) => c.toggleOrderedList(),
    },
    {
      name: "blockquote",
      icon: TextQuote,
      active: (e) => e.isActive("blockquote"),
      run: (c) => c.toggleBlockquote(),
    },
    {
      name: "codeBlock",
      icon: SquareCode,
      active: (e) => e.isActive("codeBlock"),
      run: (c) => c.toggleCodeBlock(),
    },
    { name: "rule", icon: Minus, run: (c) => c.setHorizontalRule() },
    { name: "hardBreak", icon: CornerDownLeft, run: (c) => c.setHardBreak() },
  ],
  [
    { name: "undo", icon: Undo2, enabled: (e) => e.can().undo(), run: (c) => c.undo() },
    { name: "redo", icon: Redo2, enabled: (e) => e.can().redo(), run: (c) => c.redo() },
  ],
];

const buttonClass = buttonVariants({
  variant: "ghost",
  size: "icon-sm",
  className:
    "aria-pressed:bg-muted aria-pressed:ring-1 aria-pressed:ring-foreground/30 data-disabled:opacity-40",
});

function LinkDialog({ editor, onClose }: { editor: Editor; onClose: () => void }) {
  const { t } = useTranslation();
  const id = useId();
  const current = String(editor.getAttributes("link").href ?? "");
  const [href, setHref] = useState(current);
  const [invalid, setInvalid] = useState(false);
  const back = () => editor.view.dom;

  const save = () => {
    const address = href.trim();
    if (!isAllowedLink(address)) {
      setInvalid(true);
      return;
    }
    if (editor.state.selection.empty && !current) {
      // Without selected text, the address is also the text.
      editor
        .chain()
        .insertContent({
          type: "text",
          text: address,
          marks: [{ type: "link", attrs: { href: address } }],
        })
        .run();
    } else {
      editor.chain().extendMarkRange("link").setLink({ href: address }).run();
    }
    onClose();
  };

  return (
    <ModalDialog title={t("richText.linkTitle")} onClose={onClose} returnFocus={back}>
      <form
        className="space-y-4"
        noValidate
        onSubmit={(event) => {
          event.preventDefault();
          event.stopPropagation();
          save();
        }}
      >
        <Field data-invalid={invalid || undefined}>
          <FieldLabel htmlFor={id}>{t("richText.linkAddress")}</FieldLabel>
          <Input
            id={id}
            value={href}
            inputMode="url"
            autoCapitalize="none"
            spellCheck={false}
            aria-invalid={invalid || undefined}
            aria-describedby={invalid ? `${id}-error` : `${id}-help`}
            onChange={(event) => {
              setHref(event.target.value);
              setInvalid(false);
            }}
          />
          <FieldDescription id={`${id}-help`}>{t("richText.linkHelp")}</FieldDescription>
          {invalid && <FieldError id={`${id}-error`}>{t("richText.linkInvalid")}</FieldError>}
        </Field>
        <DialogButtons onCancel={onClose}>
          {current && (
            <Button
              type="button"
              variant="outline"
              onClick={() => {
                editor.chain().extendMarkRange("link").unsetLink().run();
                onClose();
              }}
            >
              {t("richText.linkRemove")}
            </Button>
          )}
          <Button type="submit">{t("richText.linkSave")}</Button>
        </DialogButtons>
      </form>
    </ModalDialog>
  );
}

/** The asset of the selected picture, or an empty text. */
function selectedPicture(editor: Editor): string {
  const { selection } = editor.state;
  return selection instanceof NodeSelection && selection.node.type.name === Picture.name
    ? String(selection.node.attrs.asset)
    : "";
}

interface ToolsProps {
  editor: Editor;
  label: string;
  onLink: () => void;
  onPicture: () => void;
}

function Tools({ editor, label, onLink, onPicture }: ToolsProps) {
  const { t } = useTranslation();
  const home = homePath(useScope());
  const state = useEditorState({
    editor,
    selector: ({ editor: now }) => ({
      active: groups
        .flat()
        .filter((item) => item.active?.(now))
        .map((item) => item.name),
      disabled: groups
        .flat()
        .filter((item) => item.enabled?.(now) === false)
        .map((i) => i.name),
      link: now.isActive("link"),
      picture: selectedPicture(now),
    }),
  });

  return (
    <Toolbar.Root
      aria-label={label}
      className="flex flex-wrap items-center gap-0.5 border-b p-1"
      // The selection of the text stays.
      onMouseDown={(event) => event.preventDefault()}
    >
      {groups.map((group, index) => (
        <Toolbar.Group key={group[0]!.name} className="flex flex-wrap gap-0.5">
          {index > 0 && <Toolbar.Separator className="mx-1 w-px self-stretch bg-border" />}
          {group.map((item) => (
            <Toolbar.Button
              key={item.name}
              className={buttonClass}
              aria-label={t(`richText.${item.name}`)}
              title={t(`richText.${item.name}`)}
              aria-pressed={item.active ? state.active.includes(item.name) : undefined}
              disabled={state.disabled.includes(item.name)}
              onClick={(event) => item.run(run(editor, event)).run()}
            >
              <item.icon aria-hidden="true" />
            </Toolbar.Button>
          ))}
          {/* The link is with the other marks. */}
          {index === 0 && (
            <Toolbar.Button
              className={buttonClass}
              aria-label={t("richText.link")}
              title={t("richText.link")}
              aria-pressed={state.link}
              onClick={onLink}
            >
              <LinkIcon aria-hidden="true" />
            </Toolbar.Button>
          )}
          {/* The picture is with the other blocks of the text. */}
          {index === 2 && (
            <Toolbar.Button
              className={buttonClass}
              aria-label={t("richText.picture")}
              title={t("richText.picture")}
              onClick={onPicture}
            >
              <ImageIcon aria-hidden="true" />
            </Toolbar.Button>
          )}
          {index === 2 && state.picture && (
            <Toolbar.Link
              className={buttonClass}
              aria-label={t("richText.pictureDetails")}
              title={t("richText.pictureDetails")}
              href={`${home}/media/${state.picture}`}
              target="_blank"
              rel="noreferrer"
            >
              <ExternalLink aria-hidden="true" />
            </Toolbar.Link>
          )}
        </Toolbar.Group>
      ))}
    </Toolbar.Root>
  );
}

export interface RichTextEditorProps {
  id: string;
  /** The ID of the element with the name of the field. */
  labelledBy: string;
  /** The name of the field, for the name of the toolbar. */
  field: string;
  describedBy?: string;
  invalid?: boolean;
  required?: boolean;
  /** The document at the start. A new key shows another document. */
  value: JsonValue | undefined;
  onChange: (value: JsonValue | null) => void;
  /** The assets of the entry, by ID. */
  assets: Record<string, Asset>;
  /** The language of the form, for the alternative texts. */
  locale: string;
  localeName: string;
  /** The uploads that the field waits for. */
  uploads: number[];
  notTaken: NotTaken[];
  /** Uploads files for the field. */
  onUpload: (files: File[]) => number[];
  onSelectAsset: (asset: Asset) => void;
  /** Gives the form the function that puts a ready upload into the text. */
  register: (insert: InsertPicture) => () => void;
}

/** A drag of a block, which must not put anything into the text. */
const draggedBlock = "application/vnd.pdnd";

export default function RichTextEditor(props: RichTextEditorProps) {
  const { id, labelledBy, field, describedBy, invalid, required, value, onChange } = props;
  const { assets, locale, localeName, uploads, notTaken } = props;
  const { t } = useTranslation();
  const [linking, setLinking] = useState(false);
  const [choosing, setChoosing] = useState(false);
  const [notPicture, setNotPicture] = useState(false);
  // The editor keeps its first functions, so they read the newest props here.
  const latest = useRef(props);
  useEffect(() => {
    latest.current = props;
  });
  // Where the file of each pasted or dropped upload goes.
  const places = useRef(new Map<number, number>());

  const upload = (files: File[], place: number) => {
    const pictures = files.filter((file) => file.type.startsWith("image/"));
    setNotPicture(pictures.length < files.length);
    if (pictures.length > 0) {
      for (const added of latest.current.onUpload(pictures)) {
        places.current.set(added, place);
      }
    }
  };
  const frame = useRef<HTMLDivElement>(null);
  const [initial] = useState(() => value ?? "");
  // Without the focus, a command cannot move the cursor of the browser. The
  // editor must do it when it has the focus again, or the next text goes to the
  // old place.
  const cursorIsOld = useRef(false);
  const helpId = `${id}-keys`;

  const attributes: Record<string, string> = {
    id,
    role: "textbox",
    "aria-multiline": "true",
    "aria-labelledby": labelledBy,
    "aria-describedby": [describedBy, helpId].filter(Boolean).join(" "),
    class: "rich-text min-h-32 px-3 py-2 text-base outline-none md:text-sm",
  };
  if (invalid) {
    attributes["aria-invalid"] = "true";
  }
  if (required) {
    attributes["aria-required"] = "true";
  }

  const editor = useEditor({
    extensions,
    content: typeof initial === "object" ? initial : "",
    editorProps: {
      attributes,
      handleDOMEvents: {
        focus: (view) => {
          if (cursorIsOld.current) {
            cursorIsOld.current = false;
            view.focus();
          }
          return false;
        },
        // A click sets its own cursor.
        mousedown: () => {
          cursorIsOld.current = false;
          return false;
        },
      },
      handlePaste: (view, event) => {
        const data = event.clipboardData;
        // A copy from a document also has a picture of the text.
        if (!data?.files.length || data.getData("text/plain")) {
          return false;
        }
        event.preventDefault();
        upload([...data.files], view.state.selection.to);
        return true;
      },
      handleDrop: (view, event) => {
        const data = event.dataTransfer;
        const files = [...(data?.files ?? [])];
        if (!files.length && !data?.types.includes(draggedBlock)) {
          return false;
        }
        event.preventDefault();
        const at = view.posAtCoords({ left: event.clientX, top: event.clientY });
        upload(files, at?.pos ?? view.state.selection.to);
        return true;
      },
      handleKeyDown: (_, event) => {
        if (event.altKey && event.key === "F10") {
          frame.current?.querySelector<HTMLElement>('[role="toolbar"] [tabindex="0"]')?.focus();
          return true;
        }
        return false;
      },
    },
    onTransaction: ({ editor: now, transaction }) => {
      for (const [waiting, place] of places.current) {
        places.current.set(waiting, transaction.mapping.map(place));
      }
      if (!now.view.hasFocus()) {
        cursorIsOld.current = true;
      }
    },
    onUpdate: ({ editor: now }) => onChange(now.isEmpty ? null : cleanDoc(now.getJSON())),
  });

  /** Puts a picture at the place of its upload, or at the cursor. */
  const insert = useCallback(
    (asset: Asset, added?: number) => {
      const { selection, doc } = editor.state;
      const place = added === undefined ? undefined : places.current.get(added);
      // A selected picture stays.
      const range =
        place !== undefined
          ? Math.min(place, doc.content.size)
          : selection instanceof NodeSelection
            ? selection.to
            : { from: selection.from, to: selection.to };
      editor.commands.insertContentAt(range, { type: Picture.name, attrs: { asset: asset.id } });
      if (added !== undefined) {
        places.current.delete(added);
      }
      // Without a line after a last picture, the next text would replace it.
      if (editor.state.doc.lastChild?.type.name === Picture.name) {
        const end = editor.state.doc.content.size;
        editor.commands.insertContentAt(end, { type: "paragraph" });
      }
      const after = editor.state.selection;
      if (after instanceof NodeSelection) {
        editor.commands.setTextSelection(after.to);
      }
    },
    [editor],
  );

  useEffect(() => latest.current.register(insert), [insert]);

  const pictures = useMemo(() => ({ assets, locale, localeName }), [assets, locale, localeName]);
  const picked = (added: Asset[]) => {
    for (const asset of added) {
      latest.current.onSelectAsset(asset);
      insert(asset);
    }
  };

  return (
    <div
      ref={frame}
      className="rounded-lg border border-input focus-within:border-foreground has-aria-invalid:border-destructive dark:bg-input/30"
    >
      <Tools
        editor={editor}
        label={t("richText.toolbar", { field })}
        onLink={() => setLinking(true)}
        onPicture={() => setChoosing(true)}
      />
      <PictureContext value={pictures}>
        <EditorContent editor={editor} />
      </PictureContext>
      <span id={helpId} className="sr-only">
        {t("richText.help")}
      </span>
      <output className="block px-3 pb-2 text-sm text-muted-foreground empty:hidden">
        {notPicture ? t("richText.onlyPictures") : ""}
      </output>
      {/* The dialog has its own list while it is open. */}
      <div className="px-2 has-[ul]:pb-2">
        {!choosing && <UploadList show={(item) => uploads.includes(item.id)} />}
      </div>
      {linking && <LinkDialog editor={editor} onClose={() => setLinking(false)} />}
      {choosing && (
        <AssetPicker
          title={t("richText.pictureTitle", { field })}
          kinds={[AssetKind.IMAGE]}
          multiple={false}
          selected={[]}
          uploads={uploads}
          notTaken={notTaken}
          onUpload={props.onUpload}
          onAdd={picked}
          onRemove={() => {}}
          onClose={() => setChoosing(false)}
          returnFocus={() => editor.view.dom}
        />
      )}
    </div>
  );
}
