import { useEffect, useRef, useState } from "react";
import { ApiError, RecordingPage, ScreenChoice, Session, sessionPath } from "../../shared/api";
import { useSignedIn } from "../../shared/session";
import { useCapabilities } from "../../shared/capabilities";
import { RecordedEntry } from "../audit/RecordedEntry";
import { useAppTranslation } from "../../shared/i18n";
import { Notice } from "../../shared/Notice";
import { Badge, Button, Sheet, SheetContent, SheetDescription, SheetTitle, Tabs, TabsContent, TabsList, TabsTrigger, hintClass } from "@openbastion/ui";
import { Close } from "@openbastion/icons";
import { StatusBadge } from "../../shared/ui/StatusBadge";
import { OnBehalfNote } from "./OnBehalf";
import { SessionDetail } from "./SessionDetail";
import { useDirectoryDisplayNames } from "./useDirectoryDisplayNames";

const ACTIVITY_PAGE_SIZE = 20;

type DetailRequest = { id: string; promise: Promise<Session> };

export function SessionInspectionDrawer({
  sessionId,
  onClose,
  onOpenScreen,
  onOpenWorkbench,
  onOpenTerminal,
  onTerminate,
  onConflict,
  onOpenRecording,
  onOpenAlerts,
  onOpenReviews,
}: {
  sessionId: string | null;
  onClose: () => void;
  onOpenScreen: (session: Session, choice?: ScreenChoice) => void;
  onOpenWorkbench: (session: Session) => void;
  onOpenTerminal: (session: Session) => void;
  onTerminate: (session: Session) => void;
  onConflict: (sessionId: string, error: unknown) => Promise<Session | undefined>;
  onOpenRecording: (sessionId: string) => void;
  onOpenAlerts: () => void;
  onOpenReviews: () => void;
}) {
  const { api } = useSignedIn();
  const { can, visible } = useCapabilities();
  const { t, i18n } = useAppTranslation();
  const [session, setSession] = useState<Session>();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<unknown>();
  const [detailRevision, setDetailRevision] = useState(0);
  const requesterName = useDirectoryDisplayNames(session ? [session.requestedBy, session.onBehalfOf ?? ""] : [], `${sessionId ?? "closed"}:${detailRevision}`);
  const [tab, setTab] = useState("summary");
  const [activity, setActivity] = useState<RecordingPage>();
  const [activityPage, setActivityPage] = useState(1);
  const [activityLoading, setActivityLoading] = useState(false);
  const [activityError, setActivityError] = useState<unknown>();
  const [activityReadAt, setActivityReadAt] = useState<string>();
  const detailRequest = useRef<DetailRequest | undefined>(undefined);
  const activityRequest = useRef(0);
  const activityRequestedFor = useRef<string | null>(null);

  useEffect(() => {
    if (!sessionId) {
      detailRequest.current = undefined;
      activityRequest.current += 1;
      activityRequestedFor.current = null;
      setSession(undefined);
      setActivity(undefined);
      setActivityError(undefined);
      setActivityReadAt(undefined);
      setError(undefined);
      return;
    }
    let current = true;
    activityRequest.current += 1;
    activityRequestedFor.current = null;
    setSession(undefined);
    setError(undefined);
    setLoading(true);
    setTab("summary");
    setActivity(undefined);
    setActivityError(undefined);
    setActivityReadAt(undefined);
    setActivityPage(1);
    if (detailRequest.current?.id !== sessionId) {
      detailRequest.current = { id: sessionId, promise: api.request<Session>("GET", sessionPath(sessionId)) };
    }
    detailRequest.current.promise
      .then((result) => { if (current) setSession(result); })
      .catch((err: unknown) => { if (current) { setSession(undefined); setError(err); } })
      .finally(() => { if (current) setLoading(false); });
    return () => { current = false; };
  }, [api, sessionId, detailRevision]);

  async function loadActivity(pageNumber: number) {
    if (!sessionId || !can("recordings.read")) return;
    const request = ++activityRequest.current;
    setActivity(undefined);
    setActivityError(undefined);
    setActivityReadAt(undefined);
    setActivityLoading(true);
    try {
      const result = await api.request<RecordingPage>(
        "GET",
        `${sessionPath(sessionId)}/recording?page=${pageNumber}&pageSize=${ACTIVITY_PAGE_SIZE}`,
      );
      if (request === activityRequest.current) {
        setActivity(result);
        setActivityPage(pageNumber);
        setActivityReadAt(new Date().toISOString());
      }
    } catch (err) {
      if (request === activityRequest.current) {
        setActivity(undefined);
        setActivityReadAt(undefined);
        setActivityError(err);
      }
    } finally {
      if (request === activityRequest.current) setActivityLoading(false);
    }
  }

  function selectTab(next: string) {
    setTab(next);
    if (next === "activity" && activityRequestedFor.current !== sessionId && !activityLoading) {
      activityRequestedFor.current = sessionId;
      void loadActivity(1);
    }
  }

  function refreshDetail() {
    detailRequest.current = undefined;
    setDetailRevision((value) => value + 1);
  }

  function refreshActivity() {
    if (sessionId) activityRequestedFor.current = sessionId;
    void loadActivity(activityPage);
  }

  const activityDenied = activityError instanceof ApiError && activityError.status === 403;
  const detailDenied = error instanceof ApiError && error.status === 403;
  const activityHasPrevious = activityPage > 1;
  const activityHasNext = Boolean(activity && activityPage * activity.pageSize < activity.totalEntries);

  return (
    <Sheet open={Boolean(sessionId)} onOpenChange={(open) => { if (!open) onClose(); }}>
      <SheetContent
        side="right"
        className="h-full max-h-none w-[min(52rem,calc(100vw-1.5rem))] rounded-none max-sm:w-full"
        aria-label={t("sessions.inspect.title")}
      >
        <header className="flex items-start justify-between gap-4">
          <div className="min-w-0">
            <SheetTitle>{t("sessions.inspect.title")}</SheetTitle>
            <SheetDescription>{sessionId ? t("sessions.inspect.description", { id: sessionId }) : t("sessions.inspect.descriptionEmpty")}</SheetDescription>
            {session ? <div className="mt-2 flex items-center gap-2"><code>{session.id}</code><StatusBadge status={session.status} /></div> : null}
          </div>
          <Button type="button" variant="ghost" aria-label={t("sessions.inspect.close")} onClick={onClose}><Close size={18} aria-hidden="true" /></Button>
        </header>

        {loading ? <p role="status" className="py-4">{t("sessions.inspect.loading")}</p> : null}
        {!loading && error ? (
          <div className="py-3">
            <Notice error={detailDenied ? t("sessions.inspect.detailDenied") : error} />
            <Button type="button" variant="secondary" onClick={refreshDetail}>{t("common.actions.retry")}</Button>
          </div>
        ) : null}

        {!loading && session ? (
          <Tabs value={tab} onValueChange={selectTab} className="min-h-0">
            <TabsList aria-label={t("sessions.inspect.tabsAria")}>
              <TabsTrigger value="summary">{t("sessions.inspect.summary")}</TabsTrigger>
              {can("recordings.read") ? <TabsTrigger value="activity">{t("sessions.inspect.activity")}</TabsTrigger> : null}
              <TabsTrigger value="control">{t("sessions.inspect.control")}</TabsTrigger>
              <TabsTrigger value="security">{t("sessions.inspect.security")}</TabsTrigger>
            </TabsList>

            <TabsContent value="summary" className="space-y-4">
              <dl className="grid grid-cols-[minmax(8rem,0.7fr)_minmax(0,1.3fr)] gap-x-4 gap-y-3 text-sm">
                <dt className="text-fg-secondary">{t("sessions.columns.account")}</dt><dd className="break-words">{session.privilegedAccountId}</dd>
                <dt className="text-fg-secondary">{t("sessions.columns.protocol")}</dt><dd>{session.protocol.toUpperCase()}</dd>
                <dt className="text-fg-secondary">{t("sessions.columns.requester")}</dt><dd className="break-words">{requesterName(session.requestedBy)}<OnBehalfNote session={session} person={requesterName} /></dd>
                <dt className="text-fg-secondary">{t("sessions.columns.justification")}</dt><dd className="break-words">{session.justification || "—"}</dd>
                <dt className="text-fg-secondary">{t("sessions.columns.ticket")}</dt><dd>{session.ticket ? <code>{session.ticket}</code> : "—"}</dd>
                <dt className="text-fg-secondary">{t("sessions.inspect.createdAt")}</dt><dd><time dateTime={session.createdAt}>{new Date(session.createdAt).toLocaleString(i18n.language)}</time></dd>
                <dt className="text-fg-secondary">{t("sessions.columns.expires")}</dt><dd><time dateTime={session.expiresAt}>{new Date(session.expiresAt).toLocaleString(i18n.language)}</time></dd>
                <dt className="text-fg-secondary">{t("sessions.inspect.decision")}</dt><dd>{session.decidedBy ? t("sessions.inspect.decidedBy", { who: session.decidedBy }) : session.approvalRequired ? t("sessions.inspect.pendingDecision") : t("sessions.inspect.noDecisionRequired")}</dd>
                {session.decidedAt ? <><dt className="text-fg-secondary">{t("sessions.inspect.decidedAt")}</dt><dd><time dateTime={session.decidedAt}>{new Date(session.decidedAt).toLocaleString(i18n.language)}</time></dd></> : null}
              </dl>
              <p data-slot="hint" className={hintClass}>{t("sessions.inspect.summaryHint")}</p>
            </TabsContent>

            {can("recordings.read") ? (
              <TabsContent value="activity" className="space-y-4">
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div>
                    <h3 className="font-semibold">{t("sessions.inspect.activityTitle")}</h3>
                    <p data-slot="hint" className={hintClass}>{t("sessions.inspect.activitySnapshot")}</p>
                    {activityReadAt ? <p data-slot="hint" className={hintClass}>{t("sessions.inspect.activityReadAt", { date: new Date(activityReadAt).toLocaleString(i18n.language) })}</p> : null}
                  </div>
                  <div className="flex gap-2">
                    <Button type="button" variant="secondary" disabled={activityLoading} onClick={refreshActivity}>{t("sessions.inspect.refresh")}</Button>
                    {onOpenRecording ? <Button type="button" variant="secondary" onClick={() => onOpenRecording(session.id)}>{t("sessions.inspect.openReplay")}</Button> : null}
                  </div>
                </div>
                {activityLoading ? <p role="status">{t("sessions.inspect.activityLoading")}</p> : null}
                {!activityLoading && activityError ? <Notice error={activityDenied ? t("sessions.inspect.activityDenied") : activityError} /> : null}
                {!activityLoading && activity && activity.entries.length === 0 ? <p>{t("sessions.inspect.activityEmpty")}</p> : null}
                {!activityLoading && activity && activity.entries.length > 0 ? (
                  <>
                    <p data-slot="hint" className={hintClass}>{t("sessions.inspect.activityCount", { count: activity.totalEntries })}</p>
                    <ol className="space-y-3" start={(activity.page - 1) * activity.pageSize + 1}>
                      {activity.entries.map((entry, index) => (
                        <li key={`${entry.timestamp}-${index}`} className="grid gap-1 border-b border-edge pb-2">
                          <time className="text-xs text-fg-secondary" dateTime={entry.timestamp}>{new Date(entry.timestamp).toLocaleString(i18n.language)}</time>
                          <RecordedEntry entry={entry} />
                        </li>
                      ))}
                    </ol>
                    <div className="flex items-center justify-between gap-3">
                      <Button type="button" variant="secondary" disabled={!activityHasPrevious || activityLoading} onClick={() => void loadActivity(activityPage - 1)}>{t("sessions.history.previous")}</Button>
                      <span className="text-sm">{t("sessions.history.page", { page: activityPage })}</span>
                      <Button type="button" variant="secondary" disabled={!activityHasNext || activityLoading} onClick={() => void loadActivity(activityPage + 1)}>{t("sessions.history.next")}</Button>
                    </div>
                  </>
                ) : null}
                <p data-slot="hint" className={hintClass}>{t("sessions.inspect.activityAuditHint")}</p>
              </TabsContent>
            ) : null}

            <TabsContent value="control" className="space-y-4">
              <SessionDetail
                session={session}
                onOpenScreen={(_id, choice) => onOpenScreen(session, choice)}
                onOpenWorkbench={() => onOpenWorkbench(session)}
                onOpenTerminal={() => onOpenTerminal(session)}
                onTerminate={onTerminate}
                actionsClassName="sticky bottom-[-1.25rem] z-10 -mx-5 mt-4 border-t border-edge bg-surface px-5 py-4"
                onConflict={async (err) => {
                  const fresh = await onConflict(session.id, err);
                  if (fresh) setSession(fresh);
                }}
              />
            </TabsContent>

            <TabsContent value="security" className="space-y-4">
              <dl className="grid grid-cols-[minmax(8rem,0.7fr)_minmax(0,1.3fr)] gap-x-4 gap-y-3 text-sm">
                <dt className="text-fg-secondary">{t("sessions.inspect.emergencyAccess")}</dt>
                <dd><Badge tone={session.breakGlass ? "warning" : "neutral"}>{session.breakGlass ? t("sessions.active.yes") : t("sessions.active.no")}</Badge></dd>
                <dt className="text-fg-secondary">{t("sessions.inspect.approvalRequired")}</dt><dd>{session.approvalRequired ? t("sessions.active.yes") : t("sessions.active.no")}</dd>
                <dt className="text-fg-secondary">{t("sessions.inspect.decision")}</dt><dd>{session.decidedBy ? t("sessions.inspect.decidedBy", { who: session.decidedBy }) : session.approvalRequired ? t("sessions.inspect.pendingDecision") : t("sessions.inspect.noDecisionRequired")}</dd>
              </dl>
              <p data-slot="hint" className={hintClass}>{t("sessions.inspect.securityScope")}</p>
              <div className="flex flex-wrap gap-2">
                <Button type="button" variant="secondary" onClick={onOpenAlerts}>{t("sessions.inspect.openAlerts")}</Button>
                {session.breakGlass && visible("sessions.reviewBreakGlass") ? <Button type="button" variant="secondary" onClick={onOpenReviews}>{t("sessions.inspect.openReviews")}</Button> : null}
              </div>
            </TabsContent>
          </Tabs>
        ) : null}
      </SheetContent>
    </Sheet>
  );
}
