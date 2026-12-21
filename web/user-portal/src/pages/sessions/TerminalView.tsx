import { useEffect, useRef, useState, type FormEvent } from "react";
import { Alert, Button, Input, mutedTextClass } from "@openbastion/ui";
// xterm.js creates its own `.xterm-viewport` element; the terminal host scopes its scroll behavior here.
import { Terminal } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { AttachAddon } from "@xterm/addon-attach";
import { FitAddon } from "@xterm/addon-fit";
import { SearchAddon } from "@xterm/addon-search";
import { ProgramStatusAddon } from "@xterm/addon-program-status";
import { WebFontsAddon } from "@xterm/addon-web-fonts";
import { WebLinksAddon } from "@xterm/addon-web-links";
import { ApiError, type Api, type Snippet, type SnippetInput } from "../../shared/api";
import { text } from "../../shared/text";
import { safeProgramStatusText, safeTerminalLink, terminalAttachSocket, terminalWebSocketURL, validSnippet, validSnippetListResponse, validTerminalAttach, validTerminalAttachAck, validTerminalAttachTicket } from "./terminal";
import { portalActionsClass, portalFieldClass, portalFieldErrorClass, portalSectionHeadClass, portalSnippetCardClass, portalSnippetFormClass, portalSnippetListClass, portalSnippetNoticeClass, portalSnippetPreviewClass, portalSnippetsClass, portalSnippetsHeadClass, portalTerminalBodyClass, portalTerminalClass, portalTerminalHostClass, portalTerminalMainClass, portalTerminalStatusClass, portalTerminalToolbarClass } from "../../app/portal-classes";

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

export function TerminalView({ api, sessionId, onClose }: { api: Api; sessionId: string; onClose: () => void }) {
  const host = useRef<HTMLDivElement>(null);
  const [phase, setPhase] = useState<"connecting" | "ready" | "closed" | "failed">("connecting");
  const [problem, setProblem] = useState<string | null>(null);
  const [query, setQuery] = useState("");
  const [program, setProgram] = useState("");
  const search = useRef<SearchAddon | null>(null);
  const terminalInstance = useRef<Terminal | null>(null);
  const [snippetsOpen, setSnippetsOpen] = useState(false);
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
    let disposed = false;
    let socket: WebSocket | null = null;
    let terminal: Terminal | null = null;
    let fit: FitAddon | null = null;
    let resizeSubscription: { dispose(): void } | null = null;
    let statusSubscription: { dispose(): void } | null = null;
    let resizeTimer = 0;
    let pendingResize: { cols: number; rows: number } | null = null;
    let lastResize = 0;
    let attached = false;

    const fail = (message: string) => {
      if (disposed) return;
      setProblem(message);
      setPhase("failed");
      socket?.close(1000, "terminal setup failed");
    };

    async function start() {
      try {
        terminal = new Terminal({
          // The approved addons use xterm's parser API (OSC 7501); only bundled addons are loaded.
          allowProposedApi: true,
          convertEol: false,
          cursorBlink: true,
          fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace",
          fontSize: 13,
          scrollback: 5000,
          theme: { background: "#101820", foreground: "#e6edf3", cursor: "#e6edf3" },
        });
        terminalInstance.current = terminal;
        fit = new FitAddon();
        const searchAddon = new SearchAddon({ highlightLimit: 500 });
        const statusAddon = new ProgramStatusAddon();
        terminal.loadAddon(fit);
        terminal.loadAddon(searchAddon);
        terminal.loadAddon(statusAddon);
        terminal.loadAddon(new WebFontsAddon(false)); // no implicit document.fonts scan or remote font load.
        terminal.loadAddon(new WebLinksAddon((_event, uri) => {
          const safe = safeTerminalLink(uri);
          if (safe && window.confirm(text.terminal.openLinkConfirm)) window.open(safe, "_blank", "noopener,noreferrer");
        }));
        search.current = searchAddon;
        if (!host.current) return;
        terminal.open(host.current);
        fit.fit();
        statusSubscription = statusAddon.onChange((records) => {
          const latest = records.at(-1);
          setProgram(latest ? safeProgramStatusText([latest.effectiveApp, latest.title, latest.message].filter(Boolean).join(" — ")) : "");
        });

        const rawAttach = await api.connectTerminal<unknown>(sessionId);
        if (disposed) return;
        const connection = validTerminalAttach(rawAttach, sessionId);
        if (!connection) throw new Error(text.terminal.invalidAttach);
        const rawTicket = await api.createTerminalAttachTicket<unknown>(sessionId, connection.attachId);
        if (disposed) return;
        const ticket = validTerminalAttachTicket(rawTicket, connection.attachId);
        if (!ticket) throw new Error(text.terminal.invalidTicket);
        const wsURL = terminalWebSocketURL(connection.attach);
        if (!wsURL) throw new Error(text.terminal.invalidAttach);

        socket = new WebSocket(wsURL, "openbastion.terminal.v1");
        socket.binaryType = "arraybuffer";
        await new Promise<void>((resolve, reject) => {
          const timeout = window.setTimeout(() => reject(new Error(text.terminal.timeout)), 10_000);
          socket!.addEventListener("open", () => {
            if (socket!.protocol !== "openbastion.terminal.v1") {
              window.clearTimeout(timeout);
              reject(new Error(text.terminal.socketFailed));
              socket!.close(1002, "unexpected WebSocket subprotocol");
              return;
            }
            socket!.send(JSON.stringify({ type: "attach", ticket: ticket.ticket }));
          }, { once: true });
          const firstMessage = (event: MessageEvent) => {
            window.clearTimeout(timeout);
            if (!validTerminalAttachAck(event.data, connection.attachId)) {
              socket!.removeEventListener("message", firstMessage);
              reject(new Error(text.terminal.attachRejected));
              return;
            }
            socket!.removeEventListener("message", firstMessage);
            resolve();
          };
          socket!.addEventListener("message", firstMessage);
          socket!.addEventListener("error", () => { window.clearTimeout(timeout); reject(new Error(text.terminal.socketFailed)); }, { once: true });
          socket!.addEventListener("close", () => { window.clearTimeout(timeout); if (!attached) reject(new Error(text.terminal.attachRejected)); }, { once: true });
        });
        if (disposed || !terminal || !socket) return;
        if (socket.readyState !== WebSocket.OPEN) throw new Error(text.terminal.attachRejected);

        // AttachAddon is deliberately loaded only after the Gateway's matching attach ACK.
        terminal.loadAddon(new AttachAddon(terminalAttachSocket(socket)));
        attached = true;
        setPhase("ready");
        terminal.focus();
        fit.fit();
        const initialCols = Math.max(20, Math.min(300, terminal.cols));
        const initialRows = Math.max(5, Math.min(100, terminal.rows));
        if (terminal.cols !== initialCols || terminal.rows !== initialRows) terminal.resize(initialCols, initialRows);

        resizeSubscription = terminal.onResize(({ cols, rows }) => {
          if (!attached || socket?.readyState !== WebSocket.OPEN) return;
          const boundedCols = Math.max(20, Math.min(300, cols));
          const boundedRows = Math.max(5, Math.min(100, rows));
          if (cols !== boundedCols || rows !== boundedRows) {
            terminal?.resize(boundedCols, boundedRows);
            return;
          }
          pendingResize = { cols: boundedCols, rows: boundedRows };
          const wait = Math.max(0, 1000 - (Date.now() - lastResize));
          if (wait === 0) {
            lastResize = Date.now();
            socket.send(JSON.stringify({ type: "resize", ...pendingResize }));
            pendingResize = null;
          } else if (resizeTimer === 0) {
            resizeTimer = window.setTimeout(() => {
              resizeTimer = 0;
              if (socket?.readyState !== WebSocket.OPEN || !pendingResize) return;
              lastResize = Date.now();
              socket.send(JSON.stringify({ type: "resize", ...pendingResize }));
              pendingResize = null;
            }, wait);
          }
        });
        socket.addEventListener("close", () => { if (!disposed) setPhase("closed"); });
        socket.addEventListener("error", () => { if (!disposed) setPhase("closed"); });
        // Send one bounded initial size; subsequent changes use the one-per-second throttle.
        if (socket.readyState === WebSocket.OPEN) {
          socket.send(JSON.stringify({ type: "resize", cols: initialCols, rows: initialRows }));
          lastResize = Date.now();
        }
      } catch (error) {
        if (!disposed) {
          const safeMessages: string[] = [text.terminal.invalidAttach, text.terminal.invalidTicket, text.terminal.timeout, text.terminal.attachRejected, text.terminal.socketFailed];
          fail(error instanceof Error && safeMessages.includes(error.message) ? error.message : text.terminal.socketFailed);
        }
      }
    }

    void start();
    const onWindowResize = () => { if (!disposed) fit?.fit(); };
    window.addEventListener("resize", onWindowResize);
    return () => {
      disposed = true;
      attached = false;
      window.removeEventListener("resize", onWindowResize);
      window.clearTimeout(resizeTimer);
      resizeSubscription?.dispose();
      statusSubscription?.dispose();
      socket?.close(1000, "terminal closed");
      terminal?.dispose();
      if (terminalInstance.current === terminal) terminalInstance.current = null;
      search.current = null;
    };
  }, [api, sessionId]);

  useEffect(() => {
    if (!snippetsOpen) return;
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
  }, [api, snippetsOpen]);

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
    const activeTerminal = terminalInstance.current;
    if (phase !== "ready" || !activeTerminal) return;
    activeTerminal.focus();
    // xterm paste emits input data only. The server rejects line breaks and this call never sends Enter.
    activeTerminal.paste(snippet.text);
    setSnippetNotice(text.terminal.snippetInserted);
  }

  return (
    <section className={portalTerminalClass} aria-labelledby="portal-terminal-title">
      <header className={portalSectionHeadClass}>
        <div><h1 id="portal-terminal-title">{text.terminal.title}</h1><p className={mutedTextClass}>{text.sessions.sessionId} <code>{sessionId}</code></p></div>
        <div className={portalActionsClass}>
          <Button type="button" variant="secondary" aria-expanded={snippetsOpen} aria-controls="portal-snippets" onClick={() => setSnippetsOpen((open) => !open)}>{snippetsOpen ? text.terminal.snippetClose : text.terminal.snippetOpen}</Button>
          <Button type="button" variant="secondary" onClick={onClose}>{text.terminal.close}</Button>
        </div>
      </header>
      {phase === "connecting" ? <p role="status">{text.terminal.connecting}</p> : null}
      {phase === "failed" ? <Alert tone="danger">{problem ?? text.terminal.socketFailed}</Alert> : null}
      {phase === "closed" ? <Alert tone="warning">{text.terminal.closed}</Alert> : null}
      <div className={portalTerminalBodyClass} data-slot="terminal-body">
      <div className={portalTerminalMainClass} data-slot="terminal-main">
      <div className={portalTerminalToolbarClass}>
        <label><span>{text.terminal.search}</span><Input value={query} onChange={(event) => setQuery(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter") search.current?.findNext(query); }} /></label>
        <Button type="button" variant="secondary" disabled={!query} onClick={() => search.current?.findPrevious(query)}>{text.terminal.previous}</Button>
        <Button type="button" variant="secondary" disabled={!query} onClick={() => search.current?.findNext(query)}>{text.terminal.next}</Button>
      </div>
      {program ? <p className={portalTerminalStatusClass} aria-live="polite">{text.terminal.programStatus}: {program}</p> : null}
      <div ref={host} className={portalTerminalHostClass} role="region" aria-label={text.terminal.terminalRegion} />
      </div>
      {snippetsOpen ? (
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
                    <Button type="button" variant="secondary" disabled={phase !== "ready" || snippetSaving} onClick={() => insertSnippet(snippet)}>{text.terminal.snippetInsert}</Button>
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
      ) : null}
      </div>
      <p className={mutedTextClass}>{text.terminal.securityNotice}</p>
    </section>
  );
}
