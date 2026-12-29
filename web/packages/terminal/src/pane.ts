// xterm.js creates its own `.xterm-viewport` element; the terminal host scopes its scroll behavior here.
import { Terminal } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { AttachAddon } from "@xterm/addon-attach";
import { FitAddon } from "@xterm/addon-fit";
import { SearchAddon } from "@xterm/addon-search";
import { ProgramStatusAddon } from "@xterm/addon-program-status";
import { WebFontsAddon } from "@xterm/addon-web-fonts";
import { WebLinksAddon } from "@xterm/addon-web-links";
import { adoptTerminalStyles } from "./styles";
import { terminalEnd } from "./ends";
import { pasteNeedsConfirmation, safeProgramStatusText, safeTerminalLink, terminalAttachSocket, terminalWebSocketURL, podChoice, validPodOffer, validTerminalAttach, validTerminalAttachAck, validTerminalAttachTicket, type PodOffer, type TerminalAttach } from "./contract";

/** What surrounds the screen has its colour, in both themes. */
export const terminalBackground = "#101820";

const SUBPROTOCOL = "openbastion.terminal.v1";
// Above what the Gateway waits for the proxy: five seconds, or fifteen while a cluster is asked for its
// pod (pkg/terminalstream).
const ACK_TIMEOUT_MS = { ssh: 10_000, kubernetes: 25_000 } as const;
const screenClass = "h-full min-w-0 [&_.xterm]:h-full [&_.xterm-viewport]:overscroll-contain [&_.xterm-viewport]:overflow-hidden! [&_.xterm-viewport]:bg-transparent!";
// The Gateway and the proxy cut a terminal whose resizes reach them less than a second apart. Sent
// one second apart, two of them can arrive closer than that: the margin is for the network.
const RESIZE_INTERVAL_MS = 1_500;

export type PanePhase = "connecting" | "choosing" | "ready" | "closed" | "failed";

export interface PaneState {
  phase: PanePhase;
  // Why the pane never opened; null when it did.
  problem: string | null;
  // The reason the proxy gave for ending it, one of terminalEnds; null when it gave none we know.
  end: string | null;
  // What the target's program says of itself: an indication, never a decision (ADR-0201 § 8).
  program: string;
  // A pasted text that waits for the person's word. Nothing of it has been sent.
  paste: string | null;
  // The pods to choose from, while the phase is "choosing" (ADR-0238).
  offer: PodOffer | null;
}

/** The application's two requests and its words: a pane has no route, no token and no language of its own. */
export interface TerminalSource {
  /** POST /sessions/{id}/connect for a terminal. */
  connect(): Promise<unknown>;
  /** POST /sessions/{id}/attach-ticket for this attach. */
  ticket(attachId: string): Promise<unknown>;
  /** What a request that failed means for the person, never the server's own text. */
  describe(error: unknown): string;
  text(): TerminalText;
}

export interface TerminalText {
  invalidAttach: string;
  invalidTicket: string;
  timeout: string;
  attachRejected: string;
  socketFailed: string;
  openLinkConfirm: string;
}

class PaneProblem extends Error {}

/**
 * One pane: one terminal, one connection, one use (ADR-0201). It lives outside React, so that a page
 * change moves its element instead of closing its connection; only dispose() ends it. It never
 * connects again: a pane that is cut stays cut, and another one is another gesture of the person.
 */
export class TerminalPane {
  readonly element: HTMLDivElement;
  private state: PaneState = { phase: "connecting", problem: null, end: null, program: "", paste: null, offer: null };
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
  private answerOffer: ((pod: string) => void) | null = null;
  private resizeTimer = 0;
  private pendingResize: { cols: number; rows: number } | null = null;
  private lastResize = 0;

  constructor(private readonly source: TerminalSource, private readonly sessionId: string, { screenReader = false }: { screenReader?: boolean } = {}) {
    this.element = document.createElement("div");
    this.element.className = screenClass;
    this.terminal = new Terminal({
      // The approved addons use xterm's parser API (OSC 7501); only bundled addons are loaded.
      allowProposedApi: true,
      convertEol: false,
      cursorBlink: true,
      fontFamily: "ui-monospace, SFMono-Regular, Menlo, monospace",
      fontSize: 13,
      scrollback: 5000,
      screenReaderMode: screenReader,
      theme: { background: terminalBackground, foreground: "#e6edf3", cursor: "#e6edf3" },
    });
    const status = new ProgramStatusAddon();
    this.terminal.loadAddon(this.fitAddon);
    this.terminal.loadAddon(this.searchAddon);
    this.terminal.loadAddon(status);
    this.terminal.loadAddon(new WebFontsAddon(false)); // no implicit document.fonts scan or remote font load.
    this.terminal.loadAddon(new WebLinksAddon((_event, uri) => {
      const safe = safeTerminalLink(uri);
      if (safe && window.confirm(this.source.text().openLinkConfirm)) window.open(safe, "_blank", "noopener,noreferrer");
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

  /** Opens the shell in one of the pods offered. The proxy checks the choice again. */
  choosePod(pod: string): void {
    if (this.state.phase !== "choosing" || !this.state.offer?.pods.includes(pod)) return;
    this.set({ phase: "connecting", offer: null });
    this.answerOffer?.(pod);
  }

  dispose(): void {
    if (this.disposed) return;
    this.disposed = true;
    this.attached = false;
    this.state = { ...this.state, phase: "closed", paste: null, offer: null };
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

  private end(end: string | null): void {
    if (this.state.phase === "ready") this.set({ phase: "closed", end, paste: null, program: "" });
  }

  private async connect(): Promise<void> {
    const text = this.source.text();
    try {
      const connection = validTerminalAttach(await this.source.connect(), this.sessionId);
      if (this.disposed) return;
      if (!connection) throw new PaneProblem(text.invalidAttach);
      const ticket = validTerminalAttachTicket(await this.source.ticket(connection.attachId), connection);
      if (this.disposed) return;
      if (!ticket) throw new PaneProblem(text.invalidTicket);
      const url = terminalWebSocketURL(connection.attach);
      if (!url) throw new PaneProblem(text.invalidAttach);
      const socket = new WebSocket(url, SUBPROTOCOL);
      this.socket = socket;
      socket.binaryType = "arraybuffer";
      await this.acknowledged(socket, ticket.ticket, connection);
      if (this.disposed) return;
      if (socket.readyState !== WebSocket.OPEN) throw new PaneProblem(text.attachRejected);
      this.start(socket, connection.protocol);
    } catch (error) {
      if (this.disposed) return;
      // The application's words only: neither the server's text nor a library's.
      const problem = error instanceof PaneProblem ? error.message : this.source.describe(error);
      this.set({ phase: "failed", problem, offer: null });
      this.socket?.close(1000, "terminal setup failed");
    }
  }

  private acknowledged(socket: WebSocket, ticket: string, attach: TerminalAttach): Promise<void> {
    const text = this.source.text();
    return new Promise<void>((resolve, reject) => {
      let settled = false;
      const settle = (problem?: string, end: string | null = null) => {
        if (settled) return;
        settled = true;
        if (end !== null) this.set({ end });
        window.clearTimeout(timeout);
        socket.removeEventListener("message", firstMessage);
        if (problem === undefined) resolve();
        else reject(new PaneProblem(problem));
      };
      const wait = () => window.setTimeout(() => settle(text.timeout), ACK_TIMEOUT_MS[attach.protocol]);
      let timeout = wait();
      let offered = false;
      const firstMessage = (event: MessageEvent) => {
        // Once, before the ack: in which pod? How long the person has to answer is the proxy's to say.
        const offer = offered ? null : validPodOffer(event.data, attach);
        if (!offer) {
          settle(validTerminalAttachAck(event.data, attach) && this.state.phase !== "choosing" ? undefined : text.attachRejected);
          return;
        }
        offered = true;
        window.clearTimeout(timeout);
        this.answerOffer = (pod) => {
          this.answerOffer = null;
          if (settled) return;
          timeout = wait();
          socket.send(podChoice(pod));
        };
        this.set({ phase: "choosing", offer });
      };
      socket.addEventListener("open", () => {
        if (socket.protocol !== SUBPROTOCOL) {
          settle(text.socketFailed);
          socket.close(1002, "unexpected WebSocket subprotocol");
          return;
        }
        socket.send(JSON.stringify({ type: "attach", ticket }));
      }, { once: true });
      socket.addEventListener("message", firstMessage);
      socket.addEventListener("error", () => settle(text.socketFailed), { once: true });
      socket.addEventListener("close", (event) => settle(text.attachRejected, terminalEnd(attach.protocol, event)), { once: true });
    });
  }

  private start(socket: WebSocket, protocol: TerminalAttach["protocol"]): void {
    // AttachAddon is deliberately loaded only after the Gateway's matching attach ACK.
    this.terminal.loadAddon(new AttachAddon(terminalAttachSocket(socket)));
    this.attached = true;
    this.fit();
    const cols = Math.max(20, Math.min(300, this.terminal.cols));
    const rows = Math.max(5, Math.min(100, this.terminal.rows));
    if (this.terminal.cols !== cols || this.terminal.rows !== rows) this.terminal.resize(cols, rows);
    this.subscriptions.push(this.terminal.onResize((size) => this.resized(socket, size)));
    socket.addEventListener("close", (event) => this.end(terminalEnd(protocol, event)));
    socket.addEventListener("error", () => this.end(null));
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
