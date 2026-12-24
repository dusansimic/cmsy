/** The ID of the control of a field, for links that go to it. */
export const controlId = (locale: string, fieldId: string, blockId?: string) =>
  `field-${locale || "shared"}-${blockId ? `${blockId}-` : ""}${fieldId}`;

/** The ID of the button that opens a block. */
export const blockId = (locale: string, id: string) => `block-${locale || "shared"}-${id}`;

/**
 * Waits for an element, such as one in another tab, in a block that opens now,
 * or in an editor that still loads. Then it gets the focus.
 */
export function focusWhenReady(find: () => Element | null | undefined, tries = 40) {
  setTimeout(() => {
    const element = find();
    if (element instanceof HTMLElement) {
      element.focus();
      element.scrollIntoView({ block: "center" });
    } else if (tries > 0) {
      focusWhenReady(find, tries - 1);
    }
  }, 50);
}
