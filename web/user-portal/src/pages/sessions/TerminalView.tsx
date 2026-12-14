import { useEffect, useRef, useState } from "react";
import { Alert, Button, Input } from "@openbastion/ui";
// xterm.js creates its own `.xterm-viewport` element; portal.css scopes its scroll behavior here.
import { Terminal } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { AttachAddon } from "@xterm/addon-attach";
import { FitAddon } from "@xterm/addon-fit";
import { SearchAddon } from "@xterm/addon-search";
import { ProgramStatusAddon } from "@xterm/addon-program-status";
import { WebFontsAddon } from "@xterm/addon-web-fonts";
import { WebLinksAddon } from "@xterm/addon-web-links";
import { type Api } from "../../shared/api";
import { text } from "../../shared/text";
import { safeProgramStatusText, safeTerminalLink, terminalAttachSocket, terminalWebSocketURL, validTerminalAttach, validTerminalAttachAck, validTerminalAttachTicket } from "./terminal";

export function TerminalView({ api, sessionId, onClose }: { api: Api; sessionId: string; onClose: () => void }) {
  const host = useRef<HTMLDivElement>(null);
  const [phase, setPhase] = useState<"connecting" | "ready" | "closed" | "failed">("connecting");
  const [problem, setProblem] = useState<string | null>(null);
  const [query, setQuery] = useState("");
  const [program, setProgram] = useState("");
  const search = useRef<SearchAddon | null>(null);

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
      search.current = null;
    };
  }, [api, sessionId]);

  return (
    <section className="portal-terminal" aria-labelledby="portal-terminal-title">
      <header className="portal-section-head">
        <div><h1 id="portal-terminal-title">{text.terminal.title}</h1><p className="ob-muted">{text.sessions.sessionId} <code>{sessionId}</code></p></div>
        <div className="portal-actions"><Button type="button" variant="secondary" onClick={onClose}>{text.terminal.close}</Button></div>
      </header>
      {phase === "connecting" ? <p role="status">{text.terminal.connecting}</p> : null}
      {phase === "failed" ? <Alert tone="danger">{problem ?? text.terminal.socketFailed}</Alert> : null}
      {phase === "closed" ? <Alert tone="warning">{text.terminal.closed}</Alert> : null}
      <div className="portal-terminal-toolbar">
        <label><span>{text.terminal.search}</span><Input value={query} onChange={(event) => setQuery(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter") search.current?.findNext(query); }} /></label>
        <Button type="button" variant="secondary" disabled={!query} onClick={() => search.current?.findPrevious(query)}>{text.terminal.previous}</Button>
        <Button type="button" variant="secondary" disabled={!query} onClick={() => search.current?.findNext(query)}>{text.terminal.next}</Button>
      </div>
      {program ? <p className="portal-terminal-status" aria-live="polite">{text.terminal.programStatus}: {program}</p> : null}
      <div ref={host} className="portal-terminal-host" role="region" aria-label={text.terminal.terminalRegion} />
      <p className="ob-muted">{text.terminal.securityNotice}</p>
    </section>
  );
}
