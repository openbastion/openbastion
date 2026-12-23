import { useEffect, useRef, useState } from "react";
import { Alert, AppConfirmDialog, Badge, Button, FormField, Input, hintClass } from "@openbastion/ui";
import { ApiError, Session, TerminationOutcome, terminationOutcomes } from "../../shared/api";
import { useSignedIn } from "../../shared/session";
import { useAppTranslation } from "../../shared/i18n";
import { referencePillClass } from "../../shared/ui/reference-classes";

// Several active sessions ended with one reason (ADR-0224 §9). The person ends what they have seen
// and ticked: the request carries identifiers, never a filter.

export const minReasonCharacters = 10;
export const maxReasonBytes = 256;

// The server's bounds, told before the request: characters once trimmed, bytes, no control character.
export function validReason(reason: string): boolean {
  const trimmed = reason.trim();
  return [...trimmed].length >= minReasonCharacters && new TextEncoder().encode(trimmed).length <= maxReasonBytes && !/\p{Cc}/u.test(trimmed);
}

export interface TerminationResult { session: Session; outcome: TerminationOutcome }

// readResults takes an answer only when it gives one known outcome for each session asked, in the
// order asked: anything else says nothing about what was ended.
export function readResults(body: unknown, asked: Session[]): TerminationResult[] | undefined {
  const results = (body as { results?: unknown } | null | undefined)?.results;
  if (!Array.isArray(results) || results.length !== asked.length) return undefined;
  const read: TerminationResult[] = [];
  for (const [index, session] of asked.entries()) {
    const result = results[index] as { sessionId?: unknown; outcome?: unknown } | null;
    const outcome = terminationOutcomes.find((known) => known === result?.outcome);
    if (result?.sessionId !== session.id || !outcome) return undefined;
    read.push({ session, outcome });
  }
  return read;
}

export function BulkTerminationDialog({ sessions, accountName, onDone, onClose }: {
  sessions: Session[];
  accountName: (id: string) => string;
  onDone: (results: TerminationResult[]) => void;
  // uncertain: a request was sent and nothing says what it ended; the list must be read again.
  onClose: (uncertain: boolean) => void;
}) {
  const { t } = useAppTranslation();
  const { api } = useSignedIn();
  const [reason, setReason] = useState("");
  const [error, setError] = useState<string>();
  const uncertain = useRef(false);
  const accounts = [...new Set(sessions.map((session) => session.privilegedAccountId))].map((id) => {
    const name = accountName(id);
    return `${name} (${sessions.filter((session) => session.privilegedAccountId === id).length})`;
  });
  const breakGlass = sessions.filter((session) => session.breakGlass).length;

  async function submit(): Promise<boolean> {
    setError(undefined);
    try {
      const body = await api.request<unknown>("POST", "/sessions/terminate", { sessionIds: sessions.map((session) => session.id), reason: reason.trim() });
      const results = readResults(body, sessions);
      if (!results) throw new Error("not the answer to this batch");
      uncertain.current = false;
      onDone(results);
      return true;
    } catch (err) {
      // Below 500, the server refused the batch whole. Otherwise some sessions may have been ended.
      if (err instanceof ApiError && err.status < 500) {
        setError(err.status === 429 && err.retryAfter
          ? t("sessions.bulk.tooMany", { seconds: err.retryAfter })
          : t("sessions.bulk.refused", { status: err.status, message: err.message }));
      } else {
        uncertain.current = true;
        setError(t("sessions.bulk.uncertain"));
      }
      return false;
    }
  }

  // Cancel closes the dialog and is told of its closing: the list is read again once, not twice.
  function cancel() {
    const readAgain = uncertain.current;
    uncertain.current = false;
    onClose(readAgain);
  }

  return (
    <AppConfirmDialog
      title={t("sessions.bulk.title", { count: sessions.length })}
      description={t("sessions.bulk.description")}
      confirmLabel={t("sessions.bulk.confirm", { count: sessions.length })}
      cancelLabel={t("common.actions.cancel")}
      workingLabel={t("common.actions.working")}
      confirmDisabled={!validReason(reason)}
      error={error}
      onConfirm={submit}
      onCancel={cancel}
    >
      <p>{t("sessions.bulk.accounts", { accounts: accounts.join(", ") })}</p>
      {breakGlass > 0 ? <Alert tone="warning">{t("sessions.bulk.breakGlass", { count: breakGlass })}</Alert> : null}
      <FormField id="bulk-termination-reason" label={t("sessions.bulk.reason")} description={t("sessions.bulk.reasonHelp", { min: minReasonCharacters, max: maxReasonBytes })} required>
        <Input value={reason} autoComplete="off" onChange={(event) => setReason(event.target.value)} />
      </FormField>
    </AppConfirmDialog>
  );
}

const outcomeTones = {
  terminated: "success", not_active: "neutral", forbidden: "danger", not_found: "neutral", unavailable: "warning", revocation_pending: "warning",
} as const satisfies Record<TerminationOutcome, string>;

// One line per session: a batch that was worked through is not a batch that ended everything.
export function BulkTerminationResults({ results, accountName, onClose }: {
  results: TerminationResult[];
  accountName: (id: string) => string;
  onClose: () => void;
}) {
  const { t } = useAppTranslation();
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => { heading.current?.focus(); }, [results]);
  const ended = results.filter((result) => result.outcome === "terminated" || result.outcome === "revocation_pending").length;
  const open = results.filter((result) => result.outcome === "unavailable" || result.outcome === "forbidden").length;
  return (
    <section aria-labelledby="bulk-termination-results" className="grid gap-[0.6rem] [margin:0_var(--ob-reference-card-padding-x)_1rem] text-[0.8rem] [&_h4]:m-0 [&_h4]:text-[0.95rem]">
      <h4 id="bulk-termination-results" ref={heading} tabIndex={-1}>{t("sessions.bulk.resultsTitle")}</h4>
      <Alert tone={open > 0 ? "warning" : "success"}>
        {t("sessions.bulk.summary", { ended, total: results.length })}
        {open > 0 ? ` ${t("sessions.bulk.stillOpen", { count: open })}` : ""}
      </Alert>
      <ul className="grid gap-[0.4rem] m-0 p-0 [list-style:none]">
        {results.map(({ session, outcome }) => (
          <li key={session.id} className="flex flex-wrap items-center gap-[0.5rem]">
            <Badge tone={outcomeTones[outcome]} className={referencePillClass}>{t(`sessions.bulk.outcomes.${outcome}`)}</Badge>
            <span>{accountName(session.privilegedAccountId)}</span>
            <code>{session.id}</code>
            {outcome === "terminated" ? null : <span data-slot="hint" className={hintClass}>{t(`sessions.bulk.outcomeHelp.${outcome}`)}</span>}
          </li>
        ))}
      </ul>
      <div><Button type="button" variant="secondary" onClick={onClose}>{t("sessions.bulk.dismiss")}</Button></div>
    </section>
  );
}
