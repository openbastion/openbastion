import type { Api } from "../../shared/api";
import { loadOwnSession, type MySession, type SessionRead } from "./sessions";
import type { TerminalPane } from "@openbastion/terminal";

// The open terminals of the portal (ADR-0201): one tab per SSH or Kubernetes session, two to four panes, one
// connection per pane. They live here, above the pages, as the remote screens do; leaving the page
// of a terminal closes nothing, closing its tab closes its connections, and signing out closes all.
// Nothing here imports xterm: a pane is made by the page of the terminal, which is loaded on demand.

/** As many panes as the Gateway accepts attaches for one session (pkg/terminalstream). */
export const MAX_PANES = 4;
/** A bound on what one page holds open; a choice of this page, not of the server. */
export const MAX_TABS = 8;

export interface PaneEntry { id: number; pane: TerminalPane }

export interface TerminalTab {
  sessionId: string;
  panes: readonly PaneEntry[];
  /** The pane that has the keyboard, that a snippet goes to and that the search reads. */
  focused: number;
  /** The session as the server last gave it; what a cut pane is explained with. */
  session: SessionRead | null;
}

export interface WorkspaceState {
  tabs: readonly TerminalTab[];
  /** The tab last shown, where the person goes back to. */
  current: string | null;
  screenReader: boolean;
}

export type MakePane = (options: { screenReader: boolean }) => TerminalPane;

export function sessionOf(tab: TerminalTab): MySession | null {
  return tab.session !== null && typeof tab.session === "object" ? tab.session : null;
}

export class TerminalWorkspace {
  private state: WorkspaceState = { tabs: [], current: null, screenReader: false };
  private readonly listeners = new Set<() => void>();
  private nextPane = 1;
  private reads = new AbortController();

  constructor(private readonly api: Api, private readonly requester: string) {}

  snapshot = (): WorkspaceState => this.state;

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => { this.listeners.delete(listener); };
  };

  tab(sessionId: string): TerminalTab | undefined {
    return this.state.tabs.find((tab) => tab.sessionId === sessionId);
  }

  /** Shows the tab of this session, opened with one pane if it is not there. False at the limit. */
  open(sessionId: string, make: MakePane): boolean {
    if (this.tab(sessionId)) {
      if (this.state.current !== sessionId) this.set({ current: sessionId });
      return true;
    }
    if (this.state.tabs.length >= MAX_TABS) return false;
    const entry = this.entry(sessionId, make);
    this.set({ tabs: [...this.state.tabs, { sessionId, panes: [entry], focused: entry.id, session: null }], current: sessionId });
    void this.readSession(sessionId);
    return true;
  }

  addPane(sessionId: string, make: MakePane): boolean {
    const tab = this.tab(sessionId);
    if (!tab || tab.panes.length >= MAX_PANES) return false;
    const entry = this.entry(sessionId, make);
    this.update(sessionId, { panes: [...tab.panes, entry], focused: entry.id });
    return true;
  }

  /** Another pane, thus another connection, in the place of one that is cut. Only on a click. */
  replacePane(sessionId: string, paneId: number, make: MakePane): void {
    const tab = this.tab(sessionId);
    const old = tab?.panes.find((entry) => entry.id === paneId);
    if (!tab || !old) return;
    old.pane.dispose();
    const entry = this.entry(sessionId, make);
    this.update(sessionId, { panes: tab.panes.map((item) => (item === old ? entry : item)), focused: entry.id });
  }

  closePane(sessionId: string, paneId: number): void {
    const tab = this.tab(sessionId);
    const old = tab?.panes.find((entry) => entry.id === paneId);
    if (!tab || !old || tab.panes.length === 1) return;
    const at = tab.panes.indexOf(old);
    old.pane.dispose();
    const panes = tab.panes.filter((entry) => entry !== old);
    this.update(sessionId, { panes, focused: tab.focused === paneId ? panes[Math.max(0, at - 1)].id : tab.focused });
  }

  focusPane(sessionId: string, paneId: number): void {
    const tab = this.tab(sessionId);
    if (tab && tab.focused !== paneId && tab.panes.some((entry) => entry.id === paneId)) this.update(sessionId, { focused: paneId });
  }

  /** Closes the connections of this tab. The session itself stays as it is. Returns the tab to show next. */
  closeTab(sessionId: string): string | null {
    const at = this.state.tabs.findIndex((tab) => tab.sessionId === sessionId);
    if (at < 0) return this.state.current;
    const gone = this.state.tabs[at];
    const tabs = this.state.tabs.filter((tab) => tab !== gone);
    const next = tabs[Math.min(at, tabs.length - 1)]?.sessionId ?? null;
    this.set({ tabs, current: this.state.current === sessionId ? next : this.state.current });
    for (const { pane } of gone.panes) pane.dispose();
    return next;
  }

  /** Ends the session on the server, then every pane of its tab. A refusal closes nothing. */
  async terminate(sessionId: string): Promise<string | null> {
    await this.api.request<unknown>("DELETE", `/sessions/${encodeURIComponent(sessionId)}`);
    return this.closeTab(sessionId);
  }

  setScreenReader(on: boolean): void {
    for (const tab of this.state.tabs) for (const { pane } of tab.panes) pane.setScreenReader(on);
    this.set({ screenReader: on });
  }

  dispose(): void {
    this.reads.abort();
    this.reads = new AbortController();
    const { tabs } = this.state;
    this.set({ tabs: [], current: null });
    for (const tab of tabs) for (const { pane } of tab.panes) pane.dispose();
  }

  private entry(sessionId: string, make: MakePane): PaneEntry {
    const pane = make({ screenReader: this.state.screenReader });
    let phase = pane.snapshot().phase;
    pane.subscribe(() => {
      const next = pane.snapshot().phase;
      const cut = next !== phase && next === "closed";
      phase = next;
      // A new state object: what a pane says is read from the pane at each render.
      this.set({});
      // The relay says a pane is closed, not why: the session does.
      if (cut) void this.readSession(sessionId);
    });
    return { id: this.nextPane++, pane };
  }

  private async readSession(sessionId: string): Promise<void> {
    const { signal } = this.reads;
    const session = await loadOwnSession(this.api, this.requester, sessionId, signal);
    if (!signal.aborted) this.update(sessionId, { session });
  }

  private update(sessionId: string, change: Partial<TerminalTab>): void {
    this.set({ tabs: this.state.tabs.map((tab) => (tab.sessionId === sessionId ? { ...tab, ...change } : tab)) });
  }

  private set(change: Partial<WorkspaceState>): void {
    this.state = { ...this.state, ...change };
    for (const listener of [...this.listeners]) listener();
  }
}
