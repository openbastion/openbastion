import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { TerminalPane, describeEnd, pastePreview, terminalBackground, type PaneState } from "@openbastion/terminal";
import { Alert, AppConfirmDialog, Button, sectionHeadingClass } from "@openbastion/ui";
import { ApiError } from "../../shared/api";
import { useAppTranslation } from "../../shared/i18n";
import { useSignedIn } from "../../shared/session";

const opening: PaneState = { phase: "connecting", problem: null, end: null, program: "", paste: null, offer: null };
const nothing = () => () => undefined;

// The shell of a Kubernetes session (ADR-0238): one pane of the terminal the User Portal shows, given
// its connection by this application's API. Closing the panel closes the shell; a pane that is cut
// stays cut, and another connection is another click.
export default function TerminalPanel({ sessionId, onClose }: { sessionId: string; onClose: () => void }) {
  const { t, i18n } = useAppTranslation();
  const { api } = useSignedIn();
  const host = useRef<HTMLDivElement>(null);
  const [pane, setPane] = useState<TerminalPane>();
  const [connection, setConnection] = useState(0);
  const translate = useRef(t);
  translate.current = t;

  useEffect(() => {
    const say = (key: "invalid" | "timeout" | "rejected" | "unavailable" | "openLink") => translate.current(`terminal.problems.${key}`);
    const opened = new TerminalPane({
      connect: () => api.connectTerminal(sessionId),
      ticket: (attachId) => api.terminalAttachTicket(sessionId, attachId),
      describe: (problem) => (problem instanceof ApiError ? `${problem.status} — ${problem.message}` : say("unavailable")),
      text: () => ({ invalidAttach: say("invalid"), invalidTicket: say("invalid"), timeout: say("timeout"), attachRejected: say("rejected"), socketFailed: say("unavailable"), openLinkConfirm: say("openLink") }),
    }, sessionId);
    if (host.current) opened.mount(host.current);
    setPane(opened);
    return () => opened.dispose();
  }, [api, sessionId, connection]);

  const { phase, problem, end, paste, offer } = useSyncExternalStore(pane?.subscribe ?? nothing, pane?.snapshot ?? (() => opening));
  useEffect(() => { if (phase === "ready" && paste === null) pane?.focus(); }, [pane, phase, paste]);
  const told = describeEnd(end, i18n.language === "en" ? "en" : "fr");
  const preview = paste === null ? null : pastePreview(paste);
  return (
    <section aria-labelledby="session-terminal-title" className="grid gap-3 min-w-0 mt-4">
      <div data-slot="section-heading" className={sectionHeadingClass}>
        <h3 id="session-terminal-title">{t("terminal.title")}</h3>
        {phase === "closed" || phase === "failed" ? <Button type="button" variant="secondary" onClick={() => setConnection((n) => n + 1)}>{t("terminal.reopen")}</Button> : null}
        <Button type="button" variant="secondary" onClick={onClose}>{t("terminal.close")}</Button>
      </div>
      {phase === "connecting" ? <p role="status">{t("terminal.connecting")}</p> : null}
      {offer ? (
        <div role="group" aria-labelledby="session-terminal-pods" className="grid gap-2 min-w-0 rounded-md border border-edge p-3">
          <strong id="session-terminal-pods">{t("terminal.pods.title")}</strong>
          <p className="text-sm text-fg-secondary">{t("terminal.pods.hint")}</p>
          <ul className="m-0 grid max-h-64 list-none gap-2 overflow-auto p-0">
            {offer.pods.map((pod) => <li key={pod}><Button type="button" variant="secondary" className="max-w-full [overflow-wrap:anywhere]" onClick={() => pane?.choosePod(pod)}>{pod}</Button></li>)}
          </ul>
          {offer.cut ? <p className="text-sm text-fg-secondary">{t("terminal.pods.cut", { count: offer.pods.length })}</p> : null}
        </div>
      ) : null}
      {phase === "failed" ? <Alert tone="danger">{told ?? problem}</Alert> : null}
      {phase === "closed" ? <Alert tone="warning">{told ?? t("terminal.closed")}</Alert> : null}
      <div ref={host} role="region" aria-label={t("terminal.output")} data-phase={phase} className="h-[28rem] min-w-0 overflow-hidden rounded-md p-2" style={{ backgroundColor: terminalBackground }} />
      <p className="text-sm text-fg-secondary">{t("terminal.recorded")}</p>
      {preview ? (
        <AppConfirmDialog
          title={t("terminal.paste.title", { count: preview.lines })}
          description={t("terminal.paste.warning")}
          confirmLabel={t("terminal.paste.confirm")}
          cancelLabel={t("common.actions.cancel")}
          workingLabel={t("terminal.paste.confirm")}
          danger={false}
          onConfirm={async () => { pane?.confirmPaste(); return false; }}
          onCancel={() => pane?.cancelPaste()}
        >
          <pre className="max-h-[40vh] overflow-auto whitespace-pre-wrap break-words text-sm" tabIndex={0} aria-label={t("terminal.paste.preview")}><code>{preview.text}</code></pre>
          {preview.cut ? <p className="text-sm text-fg-secondary">{t("terminal.paste.cut")}</p> : null}
        </AppConfirmDialog>
      ) : null}
    </section>
  );
}
