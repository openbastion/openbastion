import { useCallback, useEffect, useRef, useState } from "react";
import { Alert, AppConfirmDialog, Button, Input, Tabs, TabsContent, TabsList, TabsTrigger, mutedTextClass } from "@openbastion/ui";
import { ApiError, type Api } from "../../shared/api";
import { useLanguage } from "../../shared/i18n/language";
import { text } from "../../shared/text";
import { useTerminalWorkspace } from "../../app/TerminalWorkspace";
import { portalActionsClass, portalSectionHeadClass, portalSnippetPreviewClass, portalTerminalBarClass, portalTerminalBodyClass, portalTerminalClass, portalTerminalHostClass, portalTerminalMainClass, portalTerminalPaneClass, portalTerminalPaneHeadClass, portalTerminalPanesClass, portalTerminalPickerClass, portalTerminalStatusClass, portalTerminalToolbarClass } from "../../app/portal-classes";
import { TerminalSnippets } from "./TerminalSnippets";
import { connectionProblem } from "./connectionProblem";
import { loadPage, type MySession } from "./sessions";
import { TerminalPane, describeEnd, pastePreview, type TerminalProtocol, type TerminalSource } from "@openbastion/terminal";
import { MAX_PANES, MAX_TABS, sessionOf, type PaneEntry, type TerminalTab } from "./terminalWorkspace";

type Names = ReadonlyMap<string, string>;

const accountName = (tab: TerminalTab, names: Names) => {
  const account = sessionOf(tab)?.privilegedAccountId;
  return account === undefined ? tab.sessionId : names.get(account) ?? account;
};

// The account, and the session too when another tab is on the same account.
const tabName = (tab: TerminalTab, names: Names, tabs: readonly TerminalTab[]) => {
  const name = accountName(tab, names);
  return tabs.some((other) => other !== tab && accountName(other, names) === name) ? `${name} · ${tab.sessionId}` : name;
};

// Why a pane is closed. The relay closes every stream the same way; the session, read again, says
// whether it ended. "missing" and "unavailable" explain nothing: the plain sentence stays.
function closedReason(tab: TerminalTab): string {
  const status = sessionOf(tab)?.status;
  return status === "expired" ? text.terminal.closedExpired : status === "terminated" ? text.terminal.closedTerminated : text.terminal.closed;
}

// The two requests of a pane and the portal's words for it.
const terminalSource = (api: Api, sessionId: string): TerminalSource => ({
  connect: () => api.connectTerminal<unknown>(sessionId),
  ticket: (attachId) => api.createTerminalAttachTicket<unknown>(sessionId, attachId),
  describe: (error) => (error instanceof ApiError ? connectionProblem(error).message : text.terminal.socketFailed),
  text: () => text.terminal,
});

// The terminals of the person's SSH sessions (ADR-0201) and of their Kubernetes ones (ADR-0238): one tab per session, up to four panes, one
// connection per pane. The address says which tab is shown; the tabs themselves live above the page.
export function TerminalView({ api, sessionId, requester, accountNames, protocols, onShow, onClose }: {
  api: Api;
  sessionId: string;
  requester: string;
  accountNames: Names;
  // What "+" offers: the SSH terminal is an option of the build.
  protocols: readonly TerminalProtocol[];
  onShow: (sessionId: string) => void;
  onClose: () => void;
}) {
  const { workspace, state } = useTerminalWorkspace();
  const make = useCallback((options: { screenReader: boolean }) => new TerminalPane(terminalSource(api, sessionId), sessionId, options), [api, sessionId]);
  const [query, setQuery] = useState("");
  const [snippetsOpen, setSnippetsOpen] = useState(false);
  const [picking, setPicking] = useState(false);
  const [ending, setEnding] = useState(false);

  useEffect(() => { workspace.open(sessionId, make); }, [workspace, sessionId, make]);
  useEffect(() => { setPicking(false); setEnding(false); }, [sessionId]);

  const tab = state.tabs.find((item) => item.sessionId === sessionId);
  const focused = tab?.panes.find((entry) => entry.id === tab.focused)?.pane;
  const leave = (next: string | null) => (next === null ? onClose() : onShow(next));

  return (
    <section className={portalTerminalClass} aria-labelledby="portal-terminal-title">
      <header className={portalSectionHeadClass}>
        <div><h1 id="portal-terminal-title">{text.terminal.title}</h1><p className={mutedTextClass}>{text.sessions.sessionId} <code>{sessionId}</code></p></div>
        <div className={portalActionsClass}>
          <Button type="button" variant="secondary" aria-expanded={snippetsOpen} aria-controls="portal-snippets" onClick={() => setSnippetsOpen((open) => !open)}>{snippetsOpen ? text.terminal.snippetClose : text.terminal.snippetOpen}</Button>
          <Button type="button" variant="secondary" aria-pressed={state.screenReader} onClick={() => workspace.setScreenReader(!state.screenReader)}>{text.terminal.screenReader}</Button>
          <Button type="button" variant="secondary" onClick={() => leave(workspace.closeTab(sessionId))}>{text.terminal.close}</Button>
          {tab ? <Button type="button" variant="danger" onClick={() => setEnding(true)}>{text.terminal.terminate}</Button> : null}
        </div>
      </header>
      <Tabs value={sessionId} onValueChange={onShow} activationMode="manual">
        <div className={portalTerminalBarClass}>
          <TabsList aria-label={text.terminal.tabs}>
            {state.tabs.map((item) => (
              <TabsTrigger key={item.sessionId} value={item.sessionId} data-session={item.sessionId}>
                {tabName(item, accountNames, state.tabs)}{item.panes.length > 1 ? ` (${text.terminal.paneCount(item.panes.length)})` : ""}
              </TabsTrigger>
            ))}
          </TabsList>
          <Button type="button" variant="ghost" aria-expanded={picking} aria-controls="portal-terminal-picker" disabled={state.tabs.length >= MAX_TABS} onClick={() => setPicking((open) => !open)}>{text.terminal.newTab}</Button>
        </div>
        {picking ? <SessionPicker protocols={protocols} api={api} requester={requester} accountNames={accountNames} opened={state.tabs.map((item) => item.sessionId)} onPick={onShow} /> : null}
        {!tab && state.tabs.length >= MAX_TABS ? <Alert tone="warning">{text.terminal.tabLimit(MAX_TABS)}</Alert> : null}
        {state.tabs.map((item) => (
          <TabsContent key={item.sessionId} value={item.sessionId}>
            {item === tab ? (
              <div className={portalTerminalBodyClass} data-slot="terminal-body">
                <div className={portalTerminalMainClass} data-slot="terminal-main">
                  <div className={portalTerminalToolbarClass}>
                    <label><span>{text.terminal.search}</span><Input value={query} onChange={(event) => setQuery(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter") focused?.findNext(query); }} /></label>
                    <Button type="button" variant="secondary" disabled={!query} onClick={() => focused?.findPrevious(query)}>{text.terminal.previous}</Button>
                    <Button type="button" variant="secondary" disabled={!query} onClick={() => focused?.findNext(query)}>{text.terminal.next}</Button>
                    <Button type="button" variant="secondary" disabled={tab.panes.length >= MAX_PANES} onClick={() => workspace.addPane(sessionId, make)}>{text.terminal.addPane}</Button>
                  </div>
                  <div className={portalTerminalPanesClass} data-panes={tab.panes.length}>
                    {tab.panes.map((entry, index) => (
                      <PaneView
                        key={entry.id}
                        entry={entry}
                        number={index + 1}
                        alone={tab.panes.length === 1}
                        focused={entry.id === tab.focused}
                        reason={closedReason(tab)}
                        reopenable={(sessionOf(tab)?.status ?? "active") === "active"}
                        onFocus={() => workspace.focusPane(sessionId, entry.id)}
                        onClose={() => workspace.closePane(sessionId, entry.id)}
                        onReopen={() => workspace.replacePane(sessionId, entry.id, make)}
                      />
                    ))}
                  </div>
                </div>
                {snippetsOpen ? <TerminalSnippets api={api} ready={focused?.snapshot().phase === "ready"} onInsert={(value) => focused?.insert(value)} /> : null}
              </div>
            ) : null}
          </TabsContent>
        ))}
      </Tabs>
      <p className={mutedTextClass}>{text.terminal.securityNotice}</p>
      {tab && ending ? <TerminateDialog name={tabName(tab, accountNames, state.tabs)} panes={tab.panes.length} onCancel={() => setEnding(false)} onConfirm={async () => leave(await workspace.terminate(sessionId))} /> : null}
    </section>
  );
}

function PaneView({ entry, number, alone, focused, reason, reopenable, onFocus, onClose, onReopen }: {
  entry: PaneEntry;
  number: number;
  alone: boolean;
  focused: boolean;
  reason: string;
  reopenable: boolean;
  onFocus: () => void;
  onClose: () => void;
  onReopen: () => void;
}) {
  const { pane } = entry;
  const { phase, problem, end, program, paste, offer } = pane.snapshot();
  // What the proxy said of the end, when it did; else what the session says.
  const told = describeEnd(end, useLanguage());
  const host = useRef<HTMLDivElement>(null);
  const cut = phase === "closed" || phase === "failed";

  // The pane keeps its own element: it is moved in and out of the page, never made again.
  useEffect(() => {
    if (host.current) pane.mount(host.current);
    return () => pane.unmount();
  }, [pane]);
  // The keyboard goes where the page says it is: to the pane just opened, or just chosen, and back once a paste is decided.
  const asking = paste !== null;
  useEffect(() => { if (focused && phase === "ready" && !asking) pane.focus(); }, [pane, focused, phase, asking]);

  return (
    <div className={portalTerminalPaneClass} role="group" aria-label={text.terminal.pane(number)} data-phase={phase} data-focused={focused} onFocus={onFocus}>
      {alone && !cut ? null : (
        <div className={portalTerminalPaneHeadClass}>
          <strong>{text.terminal.pane(number)}</strong>
          {focused && !alone ? <span>{text.terminal.keyboardHere}</span> : null}
          {cut && reopenable ? <Button type="button" variant="secondary" aria-label={text.terminal.reopenPane(number)} onClick={onReopen}>{text.terminal.reopen}</Button> : null}
          {alone ? null : <Button type="button" variant="ghost" aria-label={text.terminal.closePane(number)} onClick={onClose}>×</Button>}
        </div>
      )}
      {phase === "connecting" ? <p role="status">{text.terminal.connecting}</p> : null}
      {offer ? (
        <div role="group" aria-label={text.terminal.podsTitle} className={portalTerminalPickerClass}>
          <strong>{text.terminal.podsTitle}</strong>
          <p className={mutedTextClass}>{text.terminal.podsHint}</p>
          <ul className="max-h-64 overflow-auto">
            {offer.pods.map((pod) => <li key={pod}><Button type="button" variant="secondary" className="max-w-full [overflow-wrap:anywhere]" onClick={() => pane.choosePod(pod)}>{pod}</Button></li>)}
          </ul>
          {offer.cut ? <p className={mutedTextClass}>{text.terminal.podsCut(offer.pods.length)}</p> : null}
        </div>
      ) : null}
      {phase === "failed" ? <Alert tone="danger">{told ?? problem ?? text.terminal.socketFailed}</Alert> : null}
      {phase === "closed" ? <Alert tone="warning">{told ?? reason}</Alert> : null}
      {program ? <p className={portalTerminalStatusClass} aria-live="polite">{text.terminal.programStatus}: {program}</p> : null}
      <div ref={host} className={portalTerminalHostClass} role="region" aria-label={alone ? text.terminal.terminalRegion : text.terminal.paneRegion(number)} />
      {paste !== null ? <PasteDialog value={paste} onConfirm={() => pane.confirmPaste()} onCancel={() => pane.cancelPaste()} /> : null}
    </div>
  );
}

function PasteDialog({ value, onConfirm, onCancel }: { value: string; onConfirm: () => void; onCancel: () => void }) {
  const preview = pastePreview(value);
  return (
    <AppConfirmDialog
      title={text.terminal.pasteTitle(preview.lines)}
      description={text.terminal.pasteWarning}
      confirmLabel={text.terminal.pasteConfirm}
      cancelLabel={text.terminal.pasteCancel}
      workingLabel={text.terminal.pasteConfirm}
      danger={false}
      onConfirm={async () => { onConfirm(); return false; }}
      onCancel={onCancel}
    >
      <pre className={`${portalSnippetPreviewClass} max-h-[40vh] overflow-auto`} tabIndex={0} aria-label={text.terminal.pastePreview}><code>{preview.text}</code></pre>
      {preview.cut ? <p className={mutedTextClass}>{text.terminal.pasteCut}</p> : null}
    </AppConfirmDialog>
  );
}

function TerminateDialog({ name, panes, onConfirm, onCancel }: { name: string; panes: number; onConfirm: () => Promise<void>; onCancel: () => void }) {
  const [problem, setProblem] = useState<string | undefined>();
  const confirm = async () => {
    setProblem(undefined);
    try {
      await onConfirm();
    } catch (error) {
      setProblem(connectionProblem(error).message);
    }
    return false; // Once ended, the tab goes, and this dialog with it.
  };
  return (
    <AppConfirmDialog
      title={text.terminal.terminateTitle(name)}
      description={text.terminal.terminateWarning(panes)}
      confirmLabel={text.terminal.terminateConfirm}
      cancelLabel={text.terminal.terminateCancel}
      workingLabel={text.terminal.terminating}
      error={problem}
      onConfirm={confirm}
      onCancel={onCancel}
    />
  );
}

// "+" : a session the person already has, never an address typed by hand (ADR-0201 § 6).
function SessionPicker({ protocols, api, requester, accountNames, opened, onPick }: { protocols: readonly string[]; api: Api; requester: string; accountNames: Names; opened: readonly string[]; onPick: (sessionId: string) => void }) {
  const [found, setFound] = useState<{ sessions: MySession[]; more: boolean } | "loading" | "failed">("loading");
  useEffect(() => {
    const controller = new AbortController();
    loadPage(api, requester, "active", "", controller.signal).then(
      (page) => { if (!controller.signal.aborted) setFound(page ? { sessions: page.sessions, more: page.next !== "" } : "failed"); },
      () => { if (!controller.signal.aborted) setFound("failed"); },
    );
    return () => controller.abort();
  }, [api, requester]);

  const choices = typeof found === "object" ? found.sessions.filter((s) => protocols.includes(s.protocol) && s.status === "active" && !opened.includes(s.id)) : [];
  return (
    <div id="portal-terminal-picker" role="group" aria-label={text.terminal.pickTitle} className={portalTerminalPickerClass}>
      <strong>{text.terminal.pickTitle}</strong>
      {found === "loading" ? <p role="status">{text.terminal.pickLoading}</p> : null}
      {found === "failed" ? <Alert tone="danger">{text.terminal.pickFailed}</Alert> : null}
      {typeof found === "object" && choices.length === 0 ? <p>{text.terminal.pickEmpty}</p> : null}
      {choices.length > 0 ? (
        <ul>
          {choices.map((s) => (
            <li key={s.id}><Button type="button" variant="secondary" aria-describedby={`portal-terminal-pick-${s.id}`} onClick={() => onPick(s.id)}>{accountNames.get(s.privilegedAccountId) ?? s.privilegedAccountId}</Button> <code id={`portal-terminal-pick-${s.id}`}>{s.id}</code></li>
          ))}
        </ul>
      ) : null}
      {typeof found === "object" && found.more ? <p className={mutedTextClass}>{text.terminal.pickMore}</p> : null}
    </div>
  );
}
