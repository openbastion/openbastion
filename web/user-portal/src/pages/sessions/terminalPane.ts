// xterm.js creates its own `.xterm-viewport` element; the terminal host scopes its scroll behavior here.
import { Terminal } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { AttachAddon } from "@xterm/addon-attach";
import { FitAddon } from "@xterm/addon-fit";
import { SearchAddon } from "@xterm/addon-search";
import { ProgramStatusAddon } from "@xterm/addon-program-status";
import { WebFontsAddon } from "@xterm/addon-web-fonts";
import { WebLinksAddon } from "@xterm/addon-web-links";
import { ApiError, type Api } from "../../shared/api";
import { text } from "../../shared/text";
import { portalTerminalScreenClass } from "../../app/portal-classes";
import { connectionProblem } from "./connectionProblem";
import { adoptTerminalStyles } from "./terminalStyles";
import { pasteNeedsConfirmation, safeProgramStatusText, safeTerminalLink, terminalAttachSocket, terminalWebSocketURL, validTerminalAttach, validTerminalAttachAck, validTerminalAttachTicket } from "./terminal";

const SUBPROTOCOL = "openbastion.terminal.v1";
const ACK_TIMEOUT_MS = 10_000;
// The Gateway and the SSH proxy cut a terminal whose resizes reach them less than a second apart. Sent
// one second apart, two of them can arrive closer than that: the margin is for the network.
const RESIZE_INTERVAL_MS = 1_500;

export type PanePhase = "connecting" | "ready" | "closed" | "failed";

export interface PaneState {
  phase: PanePhase;
  // Why the pane never opened; null when it did.
  problem: string | null;
  // What the target's program says of itself: an indication, never a decision (ADR-0201 § 8).
  program: string;
  // A pasted text that waits for the person's word. Nothing of it has been sent.
  paste: string | null;
}

class PaneProblem extends Error {}

/**
 * One pane: one terminal, one connection, one use (ADR-0201). It lives outside React, so that a page
 * change moves its element instead of closing its connection; only dispose() ends it. It never
 * connects again: a pane that is cut stays cut, and another one is another gesture of the person.
 */
export class TerminalPane {
  readonly element: HTMLDivElement;
  private state: PaneState = { phase: "connecting", problem: null, program: "", paste: null };
  private readonly listeners = new Set<() => void>();
  private readonly terminal: Terminal;
  private readonly fitAddon = new FitAddon();
  private readonly searchAddon = new SearchAddon({ highlightLimit: 500 });
  private readonly subscriptions: { dispose(): void }[] = [];
  private readonly observer: ResizeObserver | null;
  private socket: WebSocket | null = null;
  private opened = false;
  private releaseStyles: () => void = () => undefined;
  private attached = false;
  private disposed = false;
  private resizeTimer = 0;
  private pendingResize: { cols: number; rows: number } | null = null;
  private lastResize = 0;

  constructor(private readonly api: Api, private readonly sessionId: string, { screenReader = false }: { screenReader?: boolean } = {}) {
    this.element = document.createElement("div");
    this.element.className = portalTerminalScreenClass;
    this.terminal = new Terminal({
      // The approved addons use xterm's parser API (OSC 7501); only bundled addons are loaded.
      allowProposedApi: true,
      convertEol: false,
      cursorBlink: true,
      fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace",
      fontSize: 13,
      scrollback: 5000,
      screenReaderMode: screenReader,
      theme: { background: "#101820", foreground: "#e6edf3", cursor: "#e6edf3" },
    });
    const status = new ProgramStatusAddon();
    this.terminal.loadAddon(this.fitAddon);
    this.terminal.loadAddon(this.searchAddon);
    this.terminal.loadAddon(status);
    this.terminal.loadAddon(new WebFontsAddon(false)); // no implicit document.fonts scan or remote font load.
    this.terminal.loadAddon(new WebLinksAddon((_event, uri) => {
      const safe = safeTerminalLink(uri);
      if (safe && window.confirm(text.terminal.openLinkConfirm)) window.open(safe, "_blank", "noopener,noreferrer");
    }));
    this.subscriptions.push(status.onChange((records) => {
      const latest = records.at(-1);
      this.set({ program: latest ? safeProgramStatusText([latest.effectiveApp, latest.title, latest.message].filter(Boolean).join(" — ")) : "" });
    }));
    // Before xterm's own handlers, which would send the text at once.
    this.element.addEventListener("paste", this.onPaste, { capture: true });
    this.observer = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(() => this.fit());
    this.observer?.observe(this.element);
    window.addEventListener("resize", this.fit);
  }

  snapshot = (): PaneState => this.state;

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => { this.listeners.delete(listener); };
  };

  /** Shows the pane in this container. The first time, it opens the terminal and its connection. */
  mount(container: HTMLElement): void {
    if (this.disposed) return;
    container.appendChild(this.element);
    if (!this.opened) {
      this.opened = true;
      this.terminal.open(this.element);
      this.releaseStyles = adoptTerminalStyles(this.terminal, this.element);
      this.fit();
      void this.connect();
      return;
    }
    this.fit();
  }

  /** Takes the pane off the page. Its connection goes on. */
  unmount(): void {
    this.element.remove();
  }

  focus(): void {
    if (!this.disposed) this.terminal.focus();
  }

  findNext(query: string): void {
    if (query) this.searchAddon.findNext(query);
  }

  findPrevious(query: string): void {
    if (query) this.searchAddon.findPrevious(query);
  }

  setScreenReader(on: boolean): void {
    if (!this.disposed) this.terminal.options.screenReaderMode = on;
  }

  /** Puts a text in the terminal as if pasted. It waits for the person when it could run by itself. */
  insert(value: string): void {
    if (this.state.phase !== "ready" || value === "") return;
    if (pasteNeedsConfirmation(value)) {
      this.set({ paste: value });
      return;
    }
    this.terminal.focus();
    this.terminal.paste(value);
  }

  confirmPaste(): void {
    const value = this.state.paste;
    this.set({ paste: null });
    if (value !== null && this.state.phase === "ready") this.terminal.paste(value);
  }

  cancelPaste(): void {
    this.set({ paste: null });
  }

  dispose(): void {
    if (this.disposed) return;
    this.disposed = true;
    this.attached = false;
    this.state = { ...this.state, phase: "closed", paste: null };
    this.listeners.clear();
    window.clearTimeout(this.resizeTimer);
    window.removeEventListener("resize", this.fit);
    this.observer?.disconnect();
    this.element.removeEventListener("paste", this.onPaste, { capture: true });
    for (const subscription of this.subscriptions) subscription.dispose();
    this.socket?.close(1000, "terminal closed");
    this.releaseStyles();
    this.terminal.dispose();
    this.element.remove();
  }

  private set(change: Partial<PaneState>): void {
    if (this.disposed) return;
    this.state = { ...this.state, ...change };
    for (const listener of [...this.listeners]) listener();
  }

  private readonly fit = (): void => {
    if (!this.disposed && this.opened && this.element.isConnected) this.fitAddon.fit();
  };

  private readonly onPaste = (event: ClipboardEvent): void => {
    event.preventDefault();
    event.stopPropagation();
    this.insert(event.clipboardData?.getData("text/plain") ?? "");
  };

  private end(): void {
    if (this.state.phase === "ready") this.set({ phase: "closed", paste: null, program: "" });
  }

  private async connect(): Promise<void> {
    try {
      const connection = validTerminalAttach(await this.api.connectTerminal<unknown>(this.sessionId), this.sessionId);
      if (this.disposed) return;
      if (!connection) throw new PaneProblem(text.terminal.invalidAttach);
      const ticket = validTerminalAttachTicket(await this.api.createTerminalAttachTicket<unknown>(this.sessionId, connection.attachId), connection.attachId);
      if (this.disposed) return;
      if (!ticket) throw new PaneProblem(text.terminal.invalidTicket);
      const url = terminalWebSocketURL(connection.attach);
      if (!url) throw new PaneProblem(text.terminal.invalidAttach);
      const socket = new WebSocket(url, SUBPROTOCOL);
      this.socket = socket;
      socket.binaryType = "arraybuffer";
      await this.acknowledged(socket, ticket.ticket, connection.attachId);
      if (this.disposed) return;
      if (socket.readyState !== WebSocket.OPEN) throw new PaneProblem(text.terminal.attachRejected);
      this.start(socket);
    } catch (error) {
      if (this.disposed) return;
      // The portal's words only: neither the server's text nor a library's.
      const problem = error instanceof PaneProblem ? error.message : error instanceof ApiError ? connectionProblem(error).message : text.terminal.socketFailed;
      this.set({ phase: "failed", problem });
      this.socket?.close(1000, "terminal setup failed");
    }
  }

  private acknowledged(socket: WebSocket, ticket: string, attachId: string): Promise<void> {
    return new Promise<void>((resolve, reject) => {
      const settle = (problem?: string) => {
        window.clearTimeout(timeout);
        socket.removeEventListener("message", firstMessage);
        if (problem === undefined) resolve();
        else reject(new PaneProblem(problem));
      };
      const timeout = window.setTimeout(() => settle(text.terminal.timeout), ACK_TIMEOUT_MS);
      const firstMessage = (event: MessageEvent) => settle(validTerminalAttachAck(event.data, attachId) ? undefined : text.terminal.attachRejected);
      socket.addEventListener("open", () => {
        if (socket.protocol !== SUBPROTOCOL) {
          settle(text.terminal.socketFailed);
          socket.close(1002, "unexpected WebSocket subprotocol");
          return;
        }
        socket.send(JSON.stringify({ type: "attach", ticket }));
      }, { once: true });
      socket.addEventListener("message", firstMessage);
      socket.addEventListener("error", () => settle(text.terminal.socketFailed), { once: true });
      socket.addEventListener("close", () => settle(text.terminal.attachRejected), { once: true });
    });
  }

  private start(socket: WebSocket): void {
    // AttachAddon is deliberately loaded only after the Gateway's matching attach ACK.
    this.terminal.loadAddon(new AttachAddon(terminalAttachSocket(socket)));
    this.attached = true;
    this.fit();
    const cols = Math.max(20, Math.min(300, this.terminal.cols));
    const rows = Math.max(5, Math.min(100, this.terminal.rows));
    if (this.terminal.cols !== cols || this.terminal.rows !== rows) this.terminal.resize(cols, rows);
    this.subscriptions.push(this.terminal.onResize((size) => this.resized(socket, size)));
    socket.addEventListener("close", () => this.end());
    socket.addEventListener("error", () => this.end());
    // Send one bounded initial size; subsequent changes are spaced (RESIZE_INTERVAL_MS).
    socket.send(JSON.stringify({ type: "resize", cols, rows }));
    this.lastResize = Date.now();
    this.set({ phase: "ready" });
  }

  private resized(socket: WebSocket, size: { cols: number; rows: number }): void {
    if (!this.attached || socket.readyState !== WebSocket.OPEN) return;
    const cols = Math.max(20, Math.min(300, size.cols));
    const rows = Math.max(5, Math.min(100, size.rows));
    if (cols !== size.cols || rows !== size.rows) {
      this.terminal.resize(cols, rows);
      return;
    }
    this.pendingResize = { cols, rows };
    if (this.resizeTimer !== 0) return;
    const send = () => {
      this.resizeTimer = 0;
      if (socket.readyState !== WebSocket.OPEN || !this.pendingResize) return;
      this.lastResize = Date.now();
      socket.send(JSON.stringify({ type: "resize", ...this.pendingResize }));
      this.pendingResize = null;
    };
    const wait = RESIZE_INTERVAL_MS - (Date.now() - this.lastResize);
    if (wait <= 0) send();
    else this.resizeTimer = window.setTimeout(send, wait);
  }
}
