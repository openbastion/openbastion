import { MAX_STATEMENT_BYTES, SUBPROTOCOL, readMessage, workbenchUrl, type CollectionRead, type ExploreWhat, type KeyRead, type Mode, type Request, type Result, type Transaction } from "./protocol";

// One tab of a workbench: one connection to the target (ADR-0237 §3). It is never opened again on its
// own, and no statement is ever sent twice (§11).

export type WorkbenchSocket = Pick<WebSocket, "send" | "close" | "onopen" | "onmessage" | "onclose" | "onerror">;
export type OpenSocket = (url: string, protocol: string) => WorkbenchSocket;
/** Asks the Gateway for a connection: where to attach, and the one-use ticket said there first. */
export type Connect = () => Promise<{ attach: string; ticket: string }>;

export interface ConnectionState {
  phase: "connecting" | "ready" | "ended";
  /** Why it ended: a word of the contract, or one of "connect_failed", "unreadable", "connection_lost". */
  end: string | null;
  /** What the application said of a refused connection. */
  problem: unknown;
  protocol: string;
  mode: Mode | null;
  version: string;
  transaction: Transaction;
  /** The statement of the person that waits for its answer. */
  running: { id: string; statement: string; since: number; cancelling: boolean } | null;
  /** The proxy undid a transaction left open (§19). */
  undone: boolean;
}

interface Pending { request: Exclude<Request, { type: "cancel" }>; resolve: (r: Result) => void; reject: (e: Error) => void }

/** The connection ended before the answer. */
export class Ended extends Error {}

export class WorkbenchConnection {
  private state: ConnectionState = { phase: "connecting", end: null, problem: null, protocol: "", mode: null, version: "", transaction: "idle", running: null, undone: false };
  private readonly listeners = new Set<() => void>();
  private socket: WorkbenchSocket | null = null;
  private readonly queue: Pending[] = [];
  private sent: Pending | null = null;
  private next = 1;

  constructor(connect: Connect, private readonly open: OpenSocket = (url, protocol) => new WebSocket(url, protocol)) {
    connect().then((granted) => this.start(granted.attach, granted.ticket), (problem: unknown) => this.finish("connect_failed", problem));
  }

  snapshot = (): ConnectionState => this.state;
  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => { this.listeners.delete(listener); };
  };

  /** Runs a statement of the person. */
  query(text: string, timeoutSeconds?: number): Promise<Result> {
    if (this.state.running) return Promise.reject(new Error("a statement is running"));
    const id = this.id();
    const answer = this.ask({ type: "query", id, text, ...(timeoutSeconds ? { timeoutSeconds } : {}) });
    if (this.state.phase === "ready") this.set({ running: { id, statement: text, since: Date.now(), cancelling: false }, undone: false });
    return answer;
  }

  /** Reads the catalogue. It waits its turn: the target runs one statement at a time. */
  explore(what: ExploreWhat, schema?: string, relation?: string): Promise<Result> {
    return this.ask({ type: "explore", id: this.id(), what, ...(schema ? { schema } : {}), ...(relation ? { relation } : {}) });
  }

  /** Reads keys or collections, the same way. */
  read(of: KeyRead | CollectionRead): Promise<Result> {
    return this.ask({ type: "explore", id: this.id(), ...of });
  }

  cancel(): void {
    const { running } = this.state;
    if (!running || running.cancelling) return;
    if (this.sent?.request.id === running.id) this.socket?.send(JSON.stringify({ type: "cancel", id: running.id } satisfies Request));
    else return; // still behind the explorer: nothing of it has left
    this.set({ running: { ...running, cancelling: true } });
  }

  /** Closes the connection; the target undoes what was not committed. */
  dispose(): void {
    this.finish("closed");
  }

  private id(): string {
    return `r${this.next++}`;
  }

  private ask(request: Pending["request"]): Promise<Result> {
    if (this.state.phase === "ended") return Promise.reject(new Ended());
    return new Promise((resolve, reject) => {
      this.queue.push({ request, resolve, reject });
      this.pump();
    });
  }

  private pump(): void {
    if (this.sent || this.state.phase !== "ready" || !this.socket) return;
    const next = this.queue.shift();
    if (!next) return;
    this.sent = next;
    this.socket.send(JSON.stringify(next.request));
  }

  private start(attach: string, ticket: string): void {
    if (this.state.phase === "ended") return;
    const url = workbenchUrl(attach, window.location);
    if (!url) return this.finish("unreadable");
    const socket = this.open(url, SUBPROTOCOL);
    this.socket = socket;
    socket.onopen = () => socket.send(JSON.stringify({ type: "attach", ticket }));
    socket.onmessage = (event: MessageEvent) => this.receive(event.data);
    socket.onerror = () => undefined; // the close that follows says it
    socket.onclose = () => this.finish("connection_lost");
  }

  private receive(data: unknown): void {
    if (this.state.phase === "ended") return;
    const m = readMessage(data);
    if (!m) return this.finish("unreadable");
    if (m.type === "end") return this.finish(m.code);
    if (m.type === "ready") {
      if (this.state.phase !== "connecting") return this.finish("unreadable");
      this.set({ phase: "ready", protocol: m.protocol, mode: m.mode, version: m.version });
      return this.pump();
    }
    if (this.state.phase !== "ready") return this.finish("unreadable");
    if (m.id === "") return this.set({ transaction: m.transaction, undone: true });
    const pending = this.sent;
    if (pending?.request.id !== m.id) return this.finish("unreadable");
    this.sent = null;
    this.set({ transaction: m.transaction, ...(this.state.running?.id === m.id ? { running: null } : {}) });
    pending.resolve(m);
    this.pump();
  }

  private finish(code: string, problem: unknown = null): void {
    if (this.state.phase === "ended") return;
    const waiting = [...(this.sent ? [this.sent] : []), ...this.queue];
    this.sent = null;
    this.queue.length = 0;
    this.set({ phase: "ended", end: code, problem, running: null, transaction: "idle" });
    this.socket?.close();
    for (const p of waiting) p.reject(new Ended());
  }

  private set(change: Partial<ConnectionState>): void {
    this.state = { ...this.state, ...change };
    for (const listener of [...this.listeners]) listener();
  }
}

export const tooLong = (statement: string): boolean => new TextEncoder().encode(statement).length > MAX_STATEMENT_BYTES;
