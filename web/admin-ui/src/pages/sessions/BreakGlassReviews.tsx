import { FormEvent, useCallback, useEffect, useState } from "react";
import { Alert, Badge, Button, FormField, Select, Textarea, dataTableClass, cn, emptyStateClass, noticeClass, sectionHeadingClass, surfaceClass, tableWrapClass, visuallyHiddenClass } from "@openbastion/ui";
import { ApiError, Page, Session, sessionPath } from "../../shared/api";
import { useSignedIn } from "../../shared/session";
import { useAppTranslation } from "../../shared/i18n";
import { Modal } from "../../shared/ui/Modal";
import { Notice } from "../../shared/Notice";
import { FormCard } from "../../shared/ui/FormCard";
import { referencePanelClass } from "../../shared/ui/reference-classes";

// ADR-0193 §6: the break-glass sessions this caller may review — granted, over, not reviewed, not
// theirs, not approved by them, on an account where they hold breakglass-review:account:{id}. The
// Broker builds the list and decides every review; the page only shows the queue and sends the
// conclusion. It never claims more than the server said: no list on a refusal, the truncation
// when the Broker stopped reading.

export type ReviewOutcome = "justified" | "unjustified";

// The Broker's rule for a note (breakglass_review.go): 1 to 256 bytes of UTF-8, no control
// character (unicode.IsControl: C0, DEL and C1). Checked here only to say so before the round
// trip; the Broker refuses anything else with a 400 whatever the page does.
export const maxReviewNoteBytes = 256;
const controlCharacter = /[\u0000-\u001f\u007f-\u009f]/;

export function reviewNoteProblem(note: string): "empty" | "tooLong" | "control" | undefined {
  if (note.length === 0) return "empty";
  if (new TextEncoder().encode(note).length > maxReviewNoteBytes) return "tooLong";
  if (controlCharacter.test(note)) return "control";
  return undefined;
}

function validPage(v: unknown): v is Page<Session> {
  if (!v || typeof v !== "object") return false;
  const p = v as Record<string, unknown>;
  return Array.isArray(p.items) && p.items.every((s) => {
    const x = s as Record<string, unknown>;
    return !!x && typeof x.id === "string" && typeof x.requestedBy === "string" && typeof x.privilegedAccountId === "string";
  });
}

export function BreakGlassReviews() {
  const { api, who } = useSignedIn();
  const { t, i18n } = useAppTranslation();
  const [page, setPage] = useState<Page<Session>>();
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string>();
  const [ok, setOk] = useState<string>();
  const [gone, setGone] = useState<string>();
  const [reviewing, setReviewing] = useState<Session>();

  const load = useCallback(async () => {
    setLoading(true);
    setLoadError(undefined);
    try {
      const result = await api.request<unknown>("GET", "/sessions?status=breakglass_review");
      if (!validPage(result)) throw new Error("not a page of sessions");
      setPage(result);
    } catch (err) {
      setPage(undefined);
      setLoadError(err instanceof ApiError && err.status === 503 ? t("sessions.reviews.errors.unavailable") : t("sessions.reviews.errors.generic"));
    } finally {
      setLoading(false);
    }
  }, [api, t]);
  useEffect(() => { void load(); }, [load]);

  const dateTime = (value?: string) => {
    const date = value ? new Date(value) : undefined;
    return date && !Number.isNaN(date.getTime())
      ? new Intl.DateTimeFormat(i18n.language, { dateStyle: "short", timeStyle: "short" }).format(date)
      : "—";
  };

  return (
    <section className={cn(surfaceClass, referencePanelClass, "breakglass-reviews")} aria-labelledby="breakglass-reviews-title">
      <div data-slot="section-heading" className={sectionHeadingClass}>
        <div>
          <h3 id="breakglass-reviews-title">{t("sessions.reviews.title")}</h3>
          <p>{t("sessions.reviews.description")}</p>
        </div>
      </div>
      <Notice error={gone} ok={ok} />
      {loading ? <p role="status" data-slot="empty-state" className={emptyStateClass}>{t("sessions.reviews.loading")}</p> : null}
      {!loading && loadError ? (
        <div role="alert" className={noticeClass}>
          <p>{loadError}</p>
          <Button onClick={() => void load()}>{t("common.actions.retry")}</Button>
        </div>
      ) : null}
      {!loading && !loadError && page && page.items.length === 0 ? <p data-slot="empty-state" className={emptyStateClass}>{t("sessions.reviews.empty")}</p> : null}
      {!loading && !loadError && page && page.items.length > 0 ? (
        <div className={tableWrapClass}>
          <table data-slot="data-table" className={dataTableClass}>
            <caption className={visuallyHiddenClass}>{t("sessions.reviews.caption")}</caption>
            <thead>
              <tr>
                <th scope="col">{t("sessions.columns.session")}</th>
                <th scope="col">{t("sessions.columns.requester")}</th>
                <th scope="col">{t("sessions.reviews.approver")}</th>
                <th scope="col">{t("sessions.columns.account")}</th>
                <th scope="col">{t("sessions.columns.justification")}</th>
                <th scope="col">{t("sessions.columns.ticket")}</th>
                <th scope="col">{t("sessions.reviews.end")}</th>
                <th scope="col">{t("sessions.columns.actions")}</th>
              </tr>
            </thead>
            <tbody>
              {page.items.map((session) => {
                // The Broker never lists these: defence in depth, the page does not offer what the
                // server would refuse (ADR-0193 §4).
                const involved = Boolean(who?.sub && (who.sub === session.requestedBy || who.sub === session.decidedBy));
                return (
                  <tr key={session.id}>
                    <td>
                      <code>{session.id}</code>
                      <div><Badge tone="warning">{t("sessions.pending.emergency")}</Badge></div>
                    </td>
                    <td>{session.requestedBy}</td>
                    <td>{session.decidedBy || t("sessions.reviews.noApprover")}</td>
                    <td>{session.privilegedAccountId}</td>
                    <td>{session.justification}</td>
                    <td>{session.ticket ? <code>{session.ticket}</code> : "—"}</td>
                    <td>{dateTime(session.expiresAt)}</td>
                    <td data-slot="table-actions">
                      {involved ? <Alert tone="warning">{t("sessions.reviews.involved")}</Alert> : (
                        <Button
                          variant="primary"
                          aria-label={t("sessions.reviews.reviewAria", { id: session.id })}
                          onClick={() => { setOk(undefined); setGone(undefined); setReviewing(session); }}
                        >
                          {t("sessions.reviews.review")}
                        </Button>
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      ) : null}
      {!loading && !loadError && page?.truncated ? <Alert tone="warning">{t("sessions.reviews.truncated")}</Alert> : null}
      {reviewing ? (
        <Modal
          open
          onOpenChange={(open) => { if (!open) setReviewing(undefined); }}
          title={t("sessions.reviews.formTitle", { id: reviewing.id })}
          description={t("sessions.reviews.formDescription", {
            requester: reviewing.requestedBy,
            account: reviewing.privilegedAccountId,
            approver: reviewing.decidedBy || t("sessions.reviews.noApprover"),
          })}
          className="breakglass-review-dialog"
        >
          <ReviewForm
            session={reviewing}
            onCancel={() => setReviewing(undefined)}
            onDone={(outcome) => {
              setReviewing(undefined);
              setOk(t(`sessions.reviews.done.${outcome}`, { id: reviewing.id }));
              void load();
            }}
            onGone={() => {
              setReviewing(undefined);
              setGone(t("sessions.reviews.errors.conflict", { id: reviewing.id }));
              void load();
            }}
          />
        </Modal>
      ) : null}
    </section>
  );
}

function ReviewForm({ session, onCancel, onDone, onGone }: {
  session: Session;
  onCancel: () => void;
  onDone: (outcome: ReviewOutcome) => void;
  onGone: () => void;
}) {
  const { api } = useSignedIn();
  const { t } = useAppTranslation();
  // No default conclusion: "justified" must be chosen, never the result of a hurried click.
  const [outcome, setOutcome] = useState<ReviewOutcome | "">("");
  const [note, setNote] = useState("");
  const [submitted, setSubmitted] = useState(false);
  const [sending, setSending] = useState(false);
  const [error, setError] = useState<unknown>();

  const noteProblem = reviewNoteProblem(note);
  const outcomeMissing = outcome === "";

  async function submit(e: FormEvent) {
    e.preventDefault();
    setSubmitted(true);
    if (outcomeMissing || noteProblem) return;
    setSending(true);
    setError(undefined);
    try {
      await api.request("POST", `${sessionPath(session.id)}/review`, { outcome, note });
      onDone(outcome);
    } catch (err) {
      // 409: reviewed by someone else meanwhile, or no longer reviewable. The queue is read again
      // rather than left showing a debt the Broker no longer holds.
      if (err instanceof ApiError && err.status === 409) {
        onGone();
        return;
      }
      setError(err);
    } finally {
      setSending(false);
    }
  }

  return (
    <FormCard
      label={t("sessions.reviews.formAria", { id: session.id })}
      submitLabel={t("sessions.reviews.submit")}
      submittingLabel={t("common.actions.working")}
      submitting={sending}
      noValidate
      onSubmit={submit}
      error={error}
      secondaryAction={<Button type="button" variant="secondary" onClick={onCancel}>{t("common.actions.cancel")}</Button>}
    >
      <FormField
        id="breakglass-review-outcome"
        label={t("sessions.reviews.outcome")}
        description={t("sessions.reviews.outcomeHelp")}
        error={submitted && outcomeMissing ? t("sessions.reviews.errors.outcome") : undefined}
        required
      >
        <Select value={outcome} onChange={(e) => setOutcome(e.target.value as ReviewOutcome | "")}>
          <option value="">{t("sessions.reviews.choose")}</option>
          <option value="justified">{t("sessions.reviews.outcomes.justified")}</option>
          <option value="unjustified">{t("sessions.reviews.outcomes.unjustified")}</option>
        </Select>
      </FormField>
      <FormField
        id="breakglass-review-note"
        label={t("sessions.reviews.note")}
        description={t("sessions.reviews.noteHelp", { max: maxReviewNoteBytes })}
        error={submitted && noteProblem ? t(`sessions.reviews.errors.note.${noteProblem}`, { max: maxReviewNoteBytes }) : undefined}
        required
      >
        <Textarea value={note} onChange={(e) => setNote(e.target.value)} rows={3} />
      </FormField>
    </FormCard>
  );
}
