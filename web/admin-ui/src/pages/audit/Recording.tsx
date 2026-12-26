import { FormEvent, useCallback, useEffect, useRef, useState } from "react";
import { Badge, FormField, Input, cn, emptyStateClass, sectionHeadingClass, surfaceClass } from "@openbastion/ui";
import { RecordingPage, sessionPath } from "../../shared/api";
import { useSignedIn } from "../../shared/session";
import { AdminPage } from "../../shared/ui/AdminPage";
import { FormCard } from "../../shared/ui/FormCard";
import { Pager } from "../../shared/ui/Pager";
import { VideoReplay } from "./VideoReplay";
import { useAppTranslation } from "../../shared/i18n";
import { SecretInjectionReconciliation } from "./SecretInjectionReconciliation";
import { RecordedEntry } from "./RecordedEntry";
import { recordedCommandsCardClass, recordedCommandsListClass } from "./recording-classes";

const pageSize = 100;

// Reading back what was typed in a session (GET /sessions/{id}/recording). Each page read is
// itself an audit event (ADR-0022). Commands are shown as text, never interpreted.
//
// The panel is the recording screen itself: the Sessions page shows it inside its
// "Enregistrements" tab, and the standalone screen wraps it with its own header.
export function RecordingPanel({ requestedSessionId, onSessionLookupComplete }: { requestedSessionId?: string | null; onSessionLookupComplete?: () => void } = {}) {
  const { t } = useAppTranslation();
  const { api } = useSignedIn();
  const [sessionId, setSessionId] = useState(requestedSessionId ?? "");
  const [page, setPage] = useState<RecordingPage>();
  const [loading, setLoading] = useState(false);
  const [hasRead, setHasRead] = useState(false);
  const [error, setError] = useState<unknown>();
  const requested = useRef<string | null>(null);

  const read = useCallback(async (n: number, targetSessionId = sessionId) => {
    setError(undefined);
    setPage(undefined);
    setLoading(true);
    try {
      setPage(await api.request<RecordingPage>("GET", `${sessionPath(targetSessionId)}/recording?page=${n}&pageSize=${pageSize}`));
      setHasRead(true);
    } catch (err) {
      setPage(undefined);
      setError(err);
      setHasRead(true);
    } finally {
      setLoading(false);
    }
  }, [api, sessionId]);

  useEffect(() => {
    if (!requestedSessionId || requested.current === requestedSessionId) return;
    requested.current = requestedSessionId;
    setSessionId(requestedSessionId);
    void read(1, requestedSessionId);
    onSessionLookupComplete?.();
  }, [requestedSessionId, read, onSessionLookupComplete]);

  return (
    <>
      <FormCard
        label={t("recording.form.label")}
        submitLabel={t("recording.form.submit")}
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          void read(1);
        }}
        error={error}
      >
        <FormField id="recording-session" label={t("recording.form.session")} required>
          <Input value={sessionId} onChange={(e) => setSessionId(e.target.value)} />
        </FormField>
      </FormCard>
      {loading ? <p data-slot="empty-state" className={emptyStateClass} role="status">{t("recording.loading")}</p> : null}
      {!loading && hasRead && page && page.entries.length === 0 ? <p data-slot="empty-state" className={emptyStateClass}>{t("recording.empty")}</p> : null}
      {!loading && page && page.entries.length > 0 ? (
        <section className={cn(surfaceClass, recordedCommandsCardClass)} aria-labelledby="recorded-commands-title">
          <div data-slot="section-heading" className={sectionHeadingClass}><h3 id="recorded-commands-title">{t("recording.sessionCommands")} <code>{page.sessionId}</code></h3><Badge>{t("recording.commandCount", { count: page.totalEntries })}</Badge></div>
          <ol className={recordedCommandsListClass} start={(page.page - 1) * page.pageSize + 1}>
            {page.entries.map((e, i) => (
              <li key={`${e.timestamp}-${i}`}>
                <time dateTime={e.timestamp}>{e.timestamp}</time> <RecordedEntry entry={e} />
              </li>
            ))}
          </ol>
          <Pager page={page.page} pageSize={page.pageSize} totalItems={page.totalEntries} noun={t("recording.noun")} onPage={(next) => void read(next, page.sessionId)} />
        </section>
      ) : null}
      <VideoReplay />
      <SecretInjectionReconciliation />
    </>
  );
}

export function Recording(props: { requestedSessionId?: string | null; onSessionLookupComplete?: () => void } = {}) {
  const { t } = useAppTranslation();
  return (
    <AdminPage title={t("recording.title")} hints={[t("recording.hint")]}>
      <RecordingPanel {...props} />
    </AdminPage>
  );
}
