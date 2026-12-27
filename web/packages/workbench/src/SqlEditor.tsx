import { useEffect, useImperativeHandle, useRef, type Ref } from "react";
import { autocompletion, closeBrackets, completionKeymap } from "@codemirror/autocomplete";
import { defaultKeymap, history, historyKeymap } from "@codemirror/commands";
import { sql } from "@codemirror/lang-sql";
import { HighlightStyle, bracketMatching, ensureSyntaxTree, syntaxHighlighting } from "@codemirror/language";
import { Compartment, EditorState, Prec, type Extension } from "@codemirror/state";
import { EditorView, drawSelection, highlightActiveLine, keymap, lineNumbers } from "@codemirror/view";
import { tags } from "@lezer/highlight";
import { batchAt, endsBatch, type Dialect } from "./sql";

// The editor of the SQL workbench. It lives in a shadow root: the page's policy refuses the <style>
// CodeMirror adds to a document, and allows the style sheets a shadow root adopts (ADR-0237,
// measured). The design tokens reach it, being inherited custom properties.

export interface SqlEditorHandle {
  /** What is selected, else the statement the cursor is in or has just left. */
  statement: () => string;
  /** Adds a statement after what is written, and puts the cursor in it. */
  add: (statement: string) => void;
  focus: () => void;
}

/** The relations known so far, by schema, with the columns that were read. */
export type Known = Record<string, Record<string, string[]>>;

const theme = EditorView.theme({
  "&": { height: "100%", color: "var(--ob-color-text-primary)", backgroundColor: "var(--ob-color-bg-surface)", fontSize: "0.875rem" },
  "&.cm-focused": { outline: "2px solid var(--ob-color-focus)", outlineOffset: "-2px" },
  ".cm-scroller": { fontFamily: "var(--ob-font-family-mono, monospace)", lineHeight: "1.5" },
  ".cm-gutters": { color: "var(--ob-color-text-secondary)", backgroundColor: "var(--ob-color-bg-surface-subtle)", borderRight: "1px solid var(--ob-color-border-subtle)" },
  ".cm-activeLine": { backgroundColor: "transparent" },
  "&.cm-focused .cm-activeLine": { backgroundColor: "var(--ob-color-bg-surface-subtle)" },
  ".cm-cursor": { borderLeftColor: "var(--ob-color-text-primary)" },
  "&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground": { backgroundColor: "var(--ob-color-accent-subtle)" },
  ".cm-tooltip": { color: "var(--ob-color-text-primary)", backgroundColor: "var(--ob-color-bg-surface-raised)", border: "1px solid var(--ob-color-border-control)" },
  ".cm-tooltip-autocomplete ul li[aria-selected]": { color: "var(--ob-color-text-on-accent)", backgroundColor: "var(--ob-color-accent)" },
});

const colours = HighlightStyle.define([
  { tag: [tags.keyword, tags.operatorKeyword], color: "var(--ob-color-accent-ink)", fontWeight: "600" },
  { tag: [tags.string, tags.special(tags.string)], color: "var(--ob-color-status-success)" },
  { tag: [tags.number, tags.bool, tags.null], color: "var(--ob-color-status-warning)" },
  { tag: [tags.typeName, tags.standard(tags.name)], color: "var(--ob-color-status-info)" },
  { tag: tags.comment, color: "var(--ob-color-text-secondary)", fontStyle: "italic" },
]);

/** The statement at the cursor, as the grammar of the dialect cuts the text; the whole selection first. */
export function statementAt(state: EditorState, dialect: Dialect): string {
  const { from, to, head } = state.selection.main;
  if (from !== to) return state.sliceDoc(from, to).trim();
  if (dialect.batches) return batchAt(state.doc.toString(), head);
  const tree = ensureSyntaxTree(state, state.doc.length, 500);
  let found = "";
  for (let node = tree?.topNode.firstChild ?? null; node; node = node.nextSibling) {
    if (node.name !== "Statement") continue;
    if (node.from > head && found) break;
    found = state.sliceDoc(node.from, node.to);
    if (node.to >= head) break;
  }
  return found.trim();
}

const language = (dialect: Dialect, known: Known): Extension =>
  sql({ dialect: dialect.editor, schema: known, defaultSchema: dialect.home ?? undefined, upperCaseKeywords: true });

export function SqlEditor({ ref, dialect, known, label, onRun }: { ref: Ref<SqlEditorHandle>; dialect: Dialect; known: Known; label: string; onRun: () => void }) {
  const host = useRef<HTMLDivElement>(null);
  const view = useRef<EditorView | null>(null);
  const compartments = useRef({ language: new Compartment(), label: new Compartment() });
  const run = useRef(onRun);
  run.current = onRun;
  const first = useRef({ dialect, known, label });

  useEffect(() => {
    const element = host.current!;
    const root = element.shadowRoot ?? element.attachShadow({ mode: "open" });
    const start = first.current;
    const editor = new EditorView({
      parent: root, root,
      state: EditorState.create({
        extensions: [
          // Tab leaves the editor, as from any other field.
          Prec.highest(keymap.of([{ key: "Mod-Enter", run: () => { run.current(); return true; } }])),
          lineNumbers(), history(), drawSelection(), highlightActiveLine(), bracketMatching(), closeBrackets(), autocompletion(),
          keymap.of([...completionKeymap, ...historyKeymap, ...defaultKeymap]),
          compartments.current.language.of(language(start.dialect, start.known)),
          compartments.current.label.of(EditorView.contentAttributes.of({ "aria-label": start.label })),
          syntaxHighlighting(colours), theme, EditorView.lineWrapping,
        ],
      }),
    });
    view.current = editor;
    return () => { view.current = null; editor.destroy(); };
  }, []);

  useEffect(() => { view.current?.dispatch({ effects: compartments.current.language.reconfigure(language(dialect, known)) }); }, [dialect, known]);
  useEffect(() => { view.current?.dispatch({ effects: compartments.current.label.reconfigure(EditorView.contentAttributes.of({ "aria-label": label })) }); }, [label]);

  useImperativeHandle(ref, () => ({
    statement: () => (view.current ? statementAt(view.current.state, dialect) : ""),
    add: (statement) => {
      const editor = view.current;
      if (!editor) return;
      const before = editor.state.doc.toString().trimEnd();
      const [apart, end] = dialect.batches ? [endsBatch(before) ? "\n" : "\nGO\n", ""] : [before.endsWith(";") ? "\n" : ";\n", ";"];
      const insert = `${before === "" ? "" : apart}${statement}${end}`;
      editor.dispatch({ changes: { from: before.length, to: editor.state.doc.length, insert }, selection: { anchor: before.length + insert.length }, scrollIntoView: true });
    },
    focus: () => view.current?.focus(),
  }), [dialect]);

  return <div ref={host} data-slot="workbench-editor" className="[height:12rem] min-w-0 overflow-hidden border border-edge-control rounded-md" />;
}
