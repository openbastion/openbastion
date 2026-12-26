import { useCallback, useEffect, useRef, useState } from "react";
import { Alert, type AlertTone } from "./components/Alert";
import { Badge } from "./components/Badge";
import { Button } from "./components/Button";
import { mutedTextClass } from "./lib/page-classes";

// The SSH command lines that wait for the caller's decision (ADR-0228 § 8, increment (c3);
// docs/architecture/command-review-contracts.md), for both applications. The server lists what the
// caller may decide and takes the decision; this component keeps one rule of its own: a line is
// approved only after it was read here, at the revision that was read. A line that cannot be read,
// or not shown exactly, can only be rejected.
//
// Reading a line is an audit event, so it takes a click: the list never reads one by itself. The list
// is read again every ten seconds, because an operator waits five minutes at most. A decision is
// sent once per click and never replayed.

export interface CommandReviewApi {
  request<T = unknown>(method: "GET" | "POST", path: string, body?: Record<string, unknown>): Promise<T>;
}

export interface CommandReview {
  id: string;
  sessionId: string;
  accountId: string;
  requesterId: string;
  initiatorId?: string;
  rule: number;
  program: string;
  expiresAt: string;
  revision: number;
}

export interface CommandReviewLabels {
  title: string;
  intro: string;
  reload: string;
  loading: string;
  empty: string;
  truncated: string;
  reviewOf: (program: string) => string;
  account: string;
  requester: string;
  initiator: string;
  session: string;
  deadline: string;
  rule: string;
  read: string;
  readLabel: (id: string) => string;
  reading: string;
  linesLabel: (id: string) => string;
  notAscii: string;
  approve: string;
  approveLabel: (id: string) => string;
  reject: string;
  rejectLabel: (id: string) => string;
  confirmLabel: (id: string) => string;
  confirmApprove: (requester: string, account: string) => string;
  confirmApproveButton: string;
  cancel: string;
  deciding: string;
  approved: (account: string) => string;
  rejected: (account: string) => string;
  gone: string;
  errors: {
    list: string;
    expired: string;
    lines: string;
    unshowable: string;
    forbidden: string;
    tooMany: (seconds?: number) => string;
    unavailable: string;
    ambiguous: string;
  };
}

export const commandReviewPollMs = 10_000;
const pageSize = 100;
const maxLines = 64;
// What the SSH proxy lets a review carry: printable characters and the plain space. Anything else
// could hide or reorder a part of the line on this screen.
const unshowable = /\p{C}|(?! )\p{Z}/u;
const notAscii = /[^\x20-\x7e]/;

type Notice = { tone: AlertTone; message: string };
type List = { phase: "loading" | "unavailable" | "expired" } | { phase: "ready"; reviews: CommandReview[]; truncated: boolean };
type Reading = { id: string; review: CommandReview; phase: "loading" | "unavailable" | "unshowable" } | { id: string; review: CommandReview; phase: "read"; lines: string[] };

const isText = (v: unknown): v is string => typeof v === "string" && v !== "";
const statusOf = (err: unknown): number | undefined => {
  const status = (err as { status?: unknown } | null)?.status;
  return typeof status === "number" ? status : undefined;
};
const aborted = (ctl: AbortController) => ctl.signal.aborted;

function validReview(v: unknown, me: string): CommandReview | null {
  if (!v || typeof v !== "object") return null;
  const r = v as Record<string, unknown>;
  if (!isText(r.id) || !/^[0-9a-f]{32}$/.test(r.id) || !isText(r.sessionId) || !isText(r.accountId) || !isText(r.requesterId) || !isText(r.program)) return null;
  if (r.initiatorId !== undefined && typeof r.initiatorId !== "string") return null;
  if (!Number.isInteger(r.rule) || !Number.isInteger(r.revision) || (r.revision as number) < 1) return null;
  if (!isText(r.expiresAt) || Number.isNaN(Date.parse(r.expiresAt))) return null;
  // Never theirs to decide: a server that says so is not believed.
  if (r.requesterId === me || r.initiatorId === me) return null;
  return {
    id: r.id, sessionId: r.sessionId, accountId: r.accountId, requesterId: r.requesterId, initiatorId: r.initiatorId || undefined,
    rule: r.rule as number, program: r.program, expiresAt: r.expiresAt, revision: r.revision as number,
  };
}

// validCommandReviews rejects a page whole when one of its rows is outside the contract.
export function validCommandReviews(v: unknown, me: string): { reviews: CommandReview[]; truncated: boolean } | null {
  const p = v as Record<string, unknown> | null;
  if (!p || typeof p !== "object" || !Array.isArray(p.items) || p.items.length > pageSize) return null;
  const reviews: CommandReview[] = [];
  for (const raw of p.items) {
    const review = validReview(raw, me);
    if (!review || (raw as { status?: unknown }).status !== "pending" || reviews.some((r) => r.id === review.id)) return null;
    reviews.push(review);
  }
  return { reviews, truncated: p.truncated === true || (typeof p.totalItems === "number" && p.totalItems > reviews.length) };
}

// reviewedLines is what can be shown as it was typed, or null.
export function reviewedLines(v: unknown): string[] | null {
  const lines = (v as { lines?: unknown } | null)?.lines;
  if (!Array.isArray(lines) || lines.length === 0 || lines.length > maxLines) return null;
  return lines.every((line) => isText(line) && !unshowable.test(line)) ? lines : null;
}

export function CommandReviews({ api, me, labels: t, locale, onSignOut, signInAgain, className, headingLevel = 2 }: {
  api: CommandReviewApi;
  me: string;
  labels: CommandReviewLabels;
  locale: string;
  onSignOut?: () => void;
  signInAgain?: string;
  className?: string;
  headingLevel?: 2 | 3;
}) {
  const [list, setList] = useState<List>({ phase: "loading" });
  const [reading, setReading] = useState<Reading | null>(null);
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<Notice | null>(null);
  const listing = useRef<AbortController | null>(null);
  const opening = useRef<AbortController | null>(null);
  const lock = useRef(false);

  // Each read of the list cancels the one before: an answer older than a decision never brings a
  // decided line back.
  const load = useCallback(async () => {
    listing.current?.abort();
    const ctl = new AbortController();
    listing.current = ctl;
    try {
      const page = validCommandReviews(await api.request("GET", `/command-reviews?page=1&pageSize=${pageSize}`), me);
      if (!aborted(ctl)) setList(page ? { phase: "ready", ...page } : { phase: "unavailable" });
    } catch (err) {
      if (!aborted(ctl)) setList({ phase: statusOf(err) === 401 ? "expired" : "unavailable" });
    }
  }, [api, me]);

  useEffect(() => {
    void load();
    // A hidden page asks nothing, and catches up when it is shown again.
    const visible = () => { if (!document.hidden && !lock.current) void load(); };
    const timer = window.setInterval(visible, commandReviewPollMs);
    document.addEventListener("visibilitychange", visible);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", visible);
      listing.current?.abort();
      opening.current?.abort();
    };
  }, [load]);

  const close = useCallback(() => { opening.current?.abort(); setReading(null); setConfirming(false); }, []);

  // The line being read is no longer waiting: decided by someone else, given up, or expired.
  useEffect(() => {
    if (list.phase !== "ready" || !reading || lock.current || list.reviews.some((r) => r.id === reading.id)) return;
    close();
    setNotice({ tone: "warning", message: t.gone });
  }, [list, reading, close, t]);

  async function read(review: CommandReview) {
    opening.current?.abort();
    const ctl = new AbortController();
    opening.current = ctl;
    setNotice(null);
    setConfirming(false);
    setReading({ id: review.id, review, phase: "loading" });
    try {
      const answer = await api.request("GET", `/command-reviews/${review.id}`);
      if (aborted(ctl)) return;
      const read = validReview(answer, me);
      if (!read || read.id !== review.id) { setReading({ id: review.id, review, phase: "unavailable" }); return; }
      const lines = reviewedLines(answer);
      setReading(lines ? { id: review.id, review: read, phase: "read", lines } : { id: review.id, review: read, phase: "unshowable" });
    } catch (err) {
      if (aborted(ctl)) return;
      switch (statusOf(err)) {
        case 401: setReading(null); setList({ phase: "expired" }); return;
        case 404: case 409: setReading(null); setNotice({ tone: "warning", message: t.gone }); void load(); return;
        default: setReading({ id: review.id, review, phase: "unavailable" });
      }
    }
  }

  async function decide(review: CommandReview, decision: "approve" | "reject") {
    if (lock.current) return;
    lock.current = true;
    setBusy(true);
    setNotice(null);
    let outcome: Notice;
    let settled = true;
    try {
      const answer = await api.request<{ id?: unknown; status?: unknown }>("POST", `/command-reviews/${review.id}/${decision}`, { revision: review.revision });
      outcome = answer?.id === review.id && answer.status === (decision === "approve" ? "approved" : "rejected")
        ? { tone: "success", message: decision === "approve" ? t.approved(review.accountId) : t.rejected(review.accountId) }
        : { tone: "warning", message: t.errors.ambiguous };
    } catch (err) {
      switch (statusOf(err)) {
        case 401: outcome = { tone: "warning", message: t.errors.expired }; break;
        case 403: outcome = { tone: "danger", message: t.errors.forbidden }; break;
        case 404: case 409: outcome = { tone: "warning", message: t.gone }; break;
        case 429: {
          const wait = (err as { retryAfter?: unknown }).retryAfter;
          outcome = { tone: "warning", message: t.errors.tooMany(typeof wait === "number" ? wait : undefined) };
          settled = false;
          break;
        }
        case 503: outcome = { tone: "danger", message: t.errors.unavailable }; settled = false; break;
        default: outcome = { tone: "warning", message: t.errors.ambiguous };
      }
    }
    setNotice(outcome);
    // Refused before anything was decided: the line stays open, to decide again by hand.
    if (settled) close(); else setConfirming(false);
    lock.current = false;
    setBusy(false);
    void load();
  }

  const Title = headingLevel === 2 ? "h2" : "h3";
  const ItemTitle = headingLevel === 2 ? "h3" : "h4";
  const time = new Intl.DateTimeFormat(locale, { timeStyle: "medium" });

  return (
    <section data-slot="command-reviews" className={className} aria-labelledby="command-reviews-title" aria-busy={list.phase === "loading"}>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <Title id="command-reviews-title" className="m-0">{t.title}</Title>
        <Button type="button" variant="secondary" disabled={busy} onClick={() => void load()}>{t.reload}</Button>
      </div>
      <p className={mutedTextClass}>{t.intro}</p>
      <div aria-live="polite">{notice ? <Alert tone={notice.tone}>{notice.message}</Alert> : null}</div>
      {list.phase === "loading" ? <p role="status">{t.loading}</p> : null}
      {list.phase === "expired" ? <Alert tone="warning">{t.errors.expired}{onSignOut && signInAgain ? <>{" "}<Button type="button" variant="ghost" onClick={onSignOut}>{signInAgain}</Button></> : null}</Alert> : null}
      {list.phase === "unavailable" ? <Alert tone="danger">{t.errors.list}</Alert> : null}
      {list.phase === "ready" && list.truncated ? <Alert tone="warning">{t.truncated}</Alert> : null}
      {list.phase === "ready" && list.reviews.length === 0 ? <p role="status">{t.empty}</p> : null}
      {list.phase === "ready" && list.reviews.length > 0 ? (
        <ol className="m-0 grid list-none gap-3 p-0" aria-label={t.title}>
          {list.reviews.map((review) => {
            const open = reading?.id === review.id ? reading : null;
            return (
              <li key={review.id} className="grid min-w-0 gap-3 rounded-lg border border-edge bg-surface p-4" aria-labelledby={`command-review-${review.id}`}>
                <ItemTitle id={`command-review-${review.id}`} className="m-0">{t.reviewOf(review.program)}</ItemTitle>
                <dl className="m-0 grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1 [&_dd]:m-0 [&_dd]:[overflow-wrap:anywhere] [&_dt]:text-fg-secondary">
                  <dt>{t.requester}</dt><dd><code>{review.requesterId}</code></dd>
                  {review.initiatorId ? <><dt>{t.initiator}</dt><dd><code>{review.initiatorId}</code></dd></> : null}
                  <dt>{t.account}</dt><dd><code>{review.accountId}</code></dd>
                  <dt>{t.session}</dt><dd><code>{review.sessionId}</code></dd>
                  <dt>{t.rule}</dt><dd>{review.rule}</dd>
                  <dt>{t.deadline}</dt><dd><time dateTime={review.expiresAt}>{time.format(new Date(review.expiresAt))}</time></dd>
                </dl>
                {open?.phase === "loading" ? <p role="status" className="m-0">{t.reading}</p> : null}
                {open?.phase === "unavailable" ? <Alert tone="danger">{t.errors.lines}</Alert> : null}
                {open?.phase === "unshowable" ? <Alert tone="danger">{t.errors.unshowable}</Alert> : null}
                {open?.phase === "read" ? (
                  <>
                    {/* One numbered row per line, so a line that wraps cannot pass for two; every space is kept. */}
                    <ol aria-label={t.linesLabel(review.id)} className="m-0 grid gap-1 rounded-md border border-edge bg-surface-muted py-3 pl-10 pr-3 [list-style:decimal]">
                      {open.lines.map((line, i) => <li key={i}><code className="block [overflow-wrap:anywhere] [white-space:break-spaces]">{line}</code></li>)}
                    </ol>
                    {open.lines.some((line) => notAscii.test(line)) ? <p className="m-0"><Badge tone="warning">{t.notAscii}</Badge></p> : null}
                  </>
                ) : null}
                {open?.phase === "read" && confirming ? (
                  <div role="group" aria-label={t.confirmLabel(review.id)} className="flex flex-wrap items-center gap-3">
                    <p className="m-0 basis-full">{t.confirmApprove(open.review.requesterId, open.review.accountId)}</p>
                    <Button type="button" variant="primary" disabled={busy} onClick={() => void decide(open.review, "approve")}>{busy ? t.deciding : t.confirmApproveButton}</Button>
                    <Button type="button" variant="ghost" disabled={busy} onClick={() => setConfirming(false)}>{t.cancel}</Button>
                  </div>
                ) : (
                  <div className="flex flex-wrap gap-3">
                    {open?.phase === "read"
                      ? <Button type="button" variant="primary" disabled={busy} aria-label={t.approveLabel(review.id)} onClick={() => { setNotice(null); setConfirming(true); }}>{t.approve}</Button>
                      : <Button type="button" variant="secondary" disabled={busy || open?.phase === "loading"} aria-label={t.readLabel(review.id)} onClick={() => void read(review)}>{t.read}</Button>}
                    <Button type="button" variant="danger" disabled={busy} aria-label={t.rejectLabel(review.id)} onClick={() => void decide(open?.review ?? review, "reject")}>{t.reject}</Button>
                  </div>
                )}
              </li>
            );
          })}
        </ol>
      ) : null}
    </section>
  );
}
