import type { Terminal } from "@xterm/xterm";

/**
 * xterm writes its colors, its fonts and its cell layout in <style> elements and `style` attributes.
 * The Gateway serves the portal with `style-src 'self'`, which ignores both: the text would be drawn in
 * the page's color on the terminal's background, unreadable. The same rules are applied through the
 * CSSOM, which that policy allows; the policy stays as it is.
 *
 * `root` is the element this terminal was opened in. The function returned undoes it.
 */
export function adoptTerminalStyles(terminal: Terminal, root: HTMLElement): () => void {
  writeCellStylesThroughCSSOM(terminal);
  const doc = root.ownerDocument;
  if (!("adoptedStyleSheets" in doc) || typeof MutationObserver === "undefined") return () => undefined;
  const sheets: CSSStyleSheet[] = [];
  const observers: MutationObserver[] = [];
  for (const element of root.querySelectorAll("style")) {
    const sheet = new CSSStyleSheet();
    const copy = () => sheet.replaceSync(element.textContent ?? "");
    copy();
    // xterm rewrites the element when the theme or the font changes.
    const observer = new MutationObserver(copy);
    observer.observe(element, { childList: true });
    sheets.push(sheet);
    observers.push(observer);
  }
  doc.adoptedStyleSheets = [...doc.adoptedStyleSheets, ...sheets];

  return () => {
    for (const observer of observers) observer.disconnect();
    doc.adoptedStyleSheets = doc.adoptedStyleSheets.filter((sheet) => !sheets.includes(sheet));
  };
}

/**
 * The colors a program asks for one by one (24 bits) are the `style` attribute of a cell, ignored too,
 * then lost when xterm sets the cell's spacing. They are written through the CSSOM at the source, which
 * no public option of xterm gives access to. Should an xterm upgrade move it, these cells fall back to
 * the terminal's own color, still readable, and the browser test of the terminal says so.
 */
function writeCellStylesThroughCSSOM(terminal: Terminal): void {
  const rows = (terminal as unknown as XtermInternals)._core?._renderService?._renderer?.value?._rowFactory;
  if (typeof rows?._addStyle === "function") rows._addStyle = (element, style) => { element.style.cssText += `${style};`; };
}

interface XtermInternals {
  _core?: { _renderService?: { _renderer?: { value?: { _rowFactory?: { _addStyle?: (element: HTMLElement, style: string) => void } } } } };
}
