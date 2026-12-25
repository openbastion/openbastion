import { useEffect, useState, type FormEvent } from "react";
import { Alert, Button, Input, mutedTextClass } from "@openbastion/ui";
import { ApiError, type Api, type Snippet, type SnippetInput } from "../../shared/api";
import { text } from "../../shared/text";
import { validSnippet, validSnippetListResponse } from "./terminal";
import { portalActionsClass, portalFieldClass, portalFieldErrorClass, portalSnippetCardClass, portalSnippetFormClass, portalSnippetListClass, portalSnippetNoticeClass, portalSnippetPreviewClass, portalSnippetsClass, portalSnippetsHeadClass } from "../../app/portal-classes";

const snippetControl = /[\u0000-\u001f\u007f-\u009f\u2028\u2029]/u;

function snippetDraftProblem(title: string, value: string): string | null {
  const normalizedTitle = title.trim();
  if (!normalizedTitle) return text.terminal.snippetTitleRequired;
  if (new TextEncoder().encode(normalizedTitle).length > 80) return text.terminal.snippetTitleTooLong;
  if (!value.trim()) return text.terminal.snippetTextRequired;
  if (new TextEncoder().encode(value).length > 4096) return text.terminal.snippetTextTooLong;
  if (snippetControl.test(title) || snippetControl.test(value)) return text.terminal.snippetSingleLine;
  return null;
}

// The person's snippets, beside the terminal (ADR-0203). onInsert puts a text in the pane that has the
// keyboard; it never runs it.
export function TerminalSnippets({ api, ready, onInsert }: { api: Api; ready: boolean; onInsert: (value: string) => void }) {
  const [snippets, setSnippets] = useState<Snippet[]>([]);
  const [snippetLoading, setSnippetLoading] = useState(false);
  const [snippetSaving, setSnippetSaving] = useState(false);
  const [snippetError, setSnippetError] = useState<string | null>(null);
  const [snippetNotice, setSnippetNotice] = useState<string | null>(null);
  const [snippetFormOpen, setSnippetFormOpen] = useState(false);
  const [editingSnippetId, setEditingSnippetId] = useState<string | null>(null);
  const [snippetTitle, setSnippetTitle] = useState("");
  const [snippetText, setSnippetText] = useState("");

  useEffect(() => {
    const controller = new AbortController();
    let disposed = false;
    setSnippetLoading(true);
    setSnippets([]);
    setSnippetError(null);
    setSnippetNotice(null);
    void api.listSnippets(controller.signal).then((raw) => {
      if (disposed) return;
      const parsed = validSnippetListResponse(raw);
      if (!parsed) throw new Error("invalid snippet response");
      setSnippets(parsed);
    }).catch(() => {
      if (!disposed && !controller.signal.aborted) setSnippetError(text.terminal.snippetLoadFailed);
    }).finally(() => {
      if (!disposed) setSnippetLoading(false);
    });
    return () => {
      disposed = true;
      controller.abort();
    };
  }, [api]);

  const draftProblem = snippetDraftProblem(snippetTitle, snippetText);

  function beginCreateSnippet() {
    setEditingSnippetId(null);
    setSnippetTitle("");
    setSnippetText("");
    setSnippetError(null);
    setSnippetNotice(null);
    setSnippetFormOpen(true);
  }

  function beginEditSnippet(snippet: Snippet) {
    setEditingSnippetId(snippet.id);
    setSnippetTitle(snippet.title);
    setSnippetText(snippet.text);
    setSnippetError(null);
    setSnippetNotice(null);
    setSnippetFormOpen(true);
  }

  async function saveSnippet(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (draftProblem || snippetSaving) return;
    const input: SnippetInput = { title: snippetTitle.trim(), text: snippetText };
    setSnippetSaving(true);
    setSnippetError(null);
    setSnippetNotice(null);
    try {
      const raw = editingSnippetId
        ? await api.updateSnippet(editingSnippetId, input)
        : await api.createSnippet(input);
      const saved = validSnippet(raw);
      if (!saved) throw new Error("invalid snippet response");
      setSnippets((current) => {
        const next = editingSnippetId
          ? current.map((item) => item.id === saved.id ? saved : item)
          : [...current, saved];
        return next.sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt));
      });
      setSnippetFormOpen(false);
      setSnippetNotice(text.terminal.snippetSaved);
    } catch (error) {
      setSnippetError(error instanceof ApiError && error.status === 409
        ? text.terminal.snippetLimit
        : text.terminal.snippetSaveFailed);
    } finally {
      setSnippetSaving(false);
    }
  }

  async function deleteSnippet(snippet: Snippet) {
    if (!window.confirm(text.terminal.snippetDeleteConfirm) || snippetSaving) return;
    setSnippetSaving(true);
    setSnippetError(null);
    setSnippetNotice(null);
    try {
      await api.deleteSnippet(snippet.id);
      setSnippets((current) => current.filter((item) => item.id !== snippet.id));
      if (editingSnippetId === snippet.id) setSnippetFormOpen(false);
      setSnippetNotice(text.terminal.snippetDeleted);
    } catch {
      setSnippetError(text.terminal.snippetDeleteFailed);
    } finally {
      setSnippetSaving(false);
    }
  }

  function insertSnippet(snippet: Snippet) {
    if (!ready) return;
    // xterm paste emits input data only. The server rejects line breaks and this call never sends Enter.
    onInsert(snippet.text);
    setSnippetNotice(text.terminal.snippetInserted);
  }

  return (
    <aside id="portal-snippets" className={portalSnippetsClass} aria-label={text.terminal.snippetPanel}>
      <div className={portalSnippetsHeadClass}>
        <div><h2>{text.terminal.snippetPanel}</h2><p className={mutedTextClass}>{text.terminal.snippetIntro}</p></div>
        <Button type="button" variant="secondary" onClick={beginCreateSnippet} disabled={snippetLoading || snippetSaving}>{text.terminal.snippetNew}</Button>
      </div>
      <Alert tone="warning">{text.terminal.snippetWarning}</Alert>
      {snippetError ? <Alert tone="danger">{snippetError}</Alert> : null}
      {snippetNotice ? <p role="status" className={portalSnippetNoticeClass}>{snippetNotice}</p> : null}
      {snippetLoading ? <p role="status">{text.terminal.snippetLoading}</p> : null}
      {!snippetLoading && snippets.length === 0 ? <p>{text.terminal.snippetEmpty}</p> : null}
      <ul className={portalSnippetListClass}>
        {snippets.map((snippet) => (
          <li key={snippet.id}>
            <article className={portalSnippetCardClass}>
              <div><h3>{snippet.title}</h3></div>
              <pre className={portalSnippetPreviewClass}><code>{snippet.text}</code></pre>
              <div className={portalActionsClass}>
                <Button type="button" variant="secondary" disabled={!ready || snippetSaving} onClick={() => insertSnippet(snippet)}>{text.terminal.snippetInsert}</Button>
                <Button type="button" variant="secondary" disabled={snippetSaving} onClick={() => beginEditSnippet(snippet)}>{text.terminal.snippetEdit}</Button>
                <Button type="button" variant="secondary" disabled={snippetSaving} onClick={() => void deleteSnippet(snippet)}>{text.terminal.snippetDelete}</Button>
              </div>
            </article>
          </li>
        ))}
      </ul>
      {snippetFormOpen ? (
        <form className={portalSnippetFormClass} onSubmit={(event) => void saveSnippet(event)}>
          <h3>{editingSnippetId ? text.terminal.snippetEdit : text.terminal.snippetNew}</h3>
          <label className={portalFieldClass} htmlFor="portal-snippet-title">
            <span>{text.terminal.snippetTitle}</span>
            <Input id="portal-snippet-title" value={snippetTitle} maxLength={80} required disabled={snippetSaving} onChange={(event) => setSnippetTitle(event.target.value)} />
          </label>
          <label className={portalFieldClass} htmlFor="portal-snippet-text">
            <span>{text.terminal.snippetText}</span>
            <textarea id="portal-snippet-text" rows={3} maxLength={4096} required disabled={snippetSaving} value={snippetText} onChange={(event) => setSnippetText(event.target.value)} />
          </label>
          <p className={mutedTextClass}>{text.terminal.snippetSingleLine}</p>
          {draftProblem ? <p className={portalFieldErrorClass} role="alert">{draftProblem}</p> : null}
          <div className={portalActionsClass}>
            <Button type="submit" disabled={Boolean(draftProblem) || snippetSaving}>{snippetSaving ? text.terminal.snippetSaving : text.terminal.snippetSave}</Button>
            <Button type="button" variant="secondary" disabled={snippetSaving} onClick={() => setSnippetFormOpen(false)}>{text.terminal.snippetCancel}</Button>
          </div>
        </form>
      ) : null}
    </aside>
  );
}
