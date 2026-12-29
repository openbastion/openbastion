import { FormEvent, Suspense, lazy, useCallback, useEffect, useRef, useState } from "react";
import { ApiError, Page, ScreenChoice, Session, SessionAlertSummary, SshTicket, sessionPath, validSshTicket, isSessionParty } from "../../shared/api";
import {
  alertTabBadgeClass, decisionActionsClass, detailClass, detailHeadingClass, emptyClass, emptyIconClass, itemAccountClass, itemClass,
  itemMetaClass, itemTopClass, listClass, listStateClass, panelHeadingClass, queueClass, searchClass, searchRowClass, sessionTabsClass,
  requestAccessDialogClass, truncatedClass, workspaceClass,
} from "./sessions-classes";
import { Notice } from "../../shared/Notice";
import { useSignedIn } from "../../shared/session";
import { AdminPage } from "../../shared/ui/AdminPage";
import { ScreenViewer } from "../screen/ScreenViewer";
import { WorkbenchPanel } from "./WorkbenchPanel";
import { AttachedScreen, SessionDetail } from "./SessionDetail";
import { SessionRequest } from "./SessionRequest";
import { OnBehalfNote, requestOutcome, requesterText } from "./OnBehalf";
import { StatusBadge } from "../../shared/ui/StatusBadge";
import { AppConfirmDialog, Badge, Button, Form, Input, Label, Tabs, TabsContent, TabsList, TabsTrigger, hintClass } from "@openbastion/ui";
import { Download, Search } from "@openbastion/icons";
import { ReferenceMetric } from "../../shared/ui/ReferenceMetric";
import { Modal } from "../../shared/ui/Modal";
import { SessionHistory } from "./SessionHistory";
import { MySessions } from "./MySessions";
import { SessionRecordings } from "./SessionRecordings";
import { SessionAlerts } from "./SessionAlerts";
import { ActiveSessions } from "./ActiveSessions";
import { SessionInspectionDrawer } from "./SessionInspectionDrawer";
import { BreakGlassReviews } from "./BreakGlassReviews";
import { SessionCommandReviews } from "./SessionCommandReviews";
import { useDirectoryDisplayNames } from "./useDirectoryDisplayNames";
import { RecordingPanel } from "../audit/Recording";
import { useRoutedView } from "../../shared/useRoutedView";
import { useAppTranslation } from "../../shared/i18n";
import { useCapabilities } from "../../shared/capabilities";
import { GatedButton } from "../../shared/ui/GatedButton";
import { referenceMetricsClass, referencePillClass, referenceTabCountClass, referenceTabsClass } from "../../shared/ui/reference-classes";

// xterm comes with it, and only with it.
const TerminalPanel = lazy(() => import("./TerminalPanel"));

export type View = "live" | "mine" | "history" | "recordings" | "alerts" | "reviews" | "commands";

function formatExpiry(value: string, locale: string): string {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "—" : date.toLocaleString(locale, { dateStyle: "short", timeStyle: "short" });
}

// The page deliberately lists only requests returned by the caller-scoped approval endpoint.
// There is no global active-session feed or SSH terminal stream in the public API/UI contract.
//
// Layout follows docs/ui/reference-screens/openbastion-sessions*.svg: one header per view, four
// indicator cards, the tab strip, then the view's panel. A figure the public API cannot produce
// stays an em dash with its reason — the reference cards' numbers are illustrative, never data.
export function Sessions({
  requestedSessionId,
  onSessionLookupComplete,
  initialView = "live",
  view: routedView,
  onViewChange,
  onOpenRecording,
  inspectionSessionId,
  onInspectSession,
  onCloseInspection,
}: {
  requestedSessionId?: string | null;
  onSessionLookupComplete?: () => void;
  onOpenRecording?: (sessionId: string) => void;
  inspectionSessionId?: string | null;
  onInspectSession?: (sessionId: string) => void;
  onCloseInspection?: () => void;
  initialView?: View;
  // ADR-0137: when the application gives them, the tab is the address (`/sessions/<view>`).
  view?: View;
  onViewChange?: (view: View) => void;
} = {}) {
  const { t, i18n } = useAppTranslation();
  const { api, who } = useSignedIn();
  const [pending, setPending] = useState<Page<Session>>();
  // The requesters of the queue, by name where the directory allows it (ADR-0214), else by ID.
  const pendingRequester = useDirectoryDisplayNames(pending?.items.flatMap((session) => [session.requestedBy, session.onBehalfOf ?? ""]) ?? []);
  const [alertSummary, setAlertSummary] = useState<SessionAlertSummary>();
  const [pendingLoading, setPendingLoading] = useState(true);
  const [decision, setDecision] = useState<{ kind: "approve" | "reject" | "terminate"; session: Session }>();
  const [error, setError] = useState<unknown>();
  const [ok, setOk] = useState<string>();
  const [lookup, setLookup] = useState("");
  const [found, setFound] = useState<Session>();
  const [screen, setScreen] = useState<AttachedScreen>();
  // The session whose workbench is open: leaving it, for another session or for its end, closes it.
  const [workbench, setWorkbench] = useState<string>();
  // The session whose terminal is open, under the same rule.
  const [terminal, setTerminal] = useState<string>();
  const [sshTicket, setSshTicket] = useState<{ sessionId: string; ticket: SshTicket }>();
  const [sshTicketBusy, setSshTicketBusy] = useState(false);
  const sshTicketBusyRef = useRef(false);
  const sshTicketGeneration = useRef(0);
  const discardSshTicket = useCallback(() => {
    sshTicketGeneration.current += 1;
    setSshTicket(undefined);
  }, []);
  const { can, visible } = useCapabilities();
  // ADR-0131: the recordings tab is for those who may replay; the others stay on the live view.
  const recordingsShown = visible("recordings.read");
  // ADR-0193: the review queue is for those who hold a review policy; nobody else has one to see.
  const reviewsShown = visible("sessions.reviewBreakGlass");
  // ADR-0228: the commands that wait for another person, for those who hold that right.
  const commandsShown = visible("sessions.reviewCommands");
  const [chosenView, setView] = useRoutedView<View>(initialView, routedView, onViewChange);
  const view: View = (chosenView === "recordings" && !recordingsShown) || (chosenView === "reviews" && !reviewsShown) || (chosenView === "commands" && !commandsShown) ? "live" : chosenView;
  const [requestFormOpen, setRequestFormOpen] = useState(false);
  // The recording screen lives in this page's "Enregistrements" tab: the library opens its
  // replay here instead of sending the operator to another page.
  const [replaySessionId, setReplaySessionId] = useState<string>();
  const [localInspectionId, setLocalInspectionId] = useState<string | null | undefined>(undefined);
  const activeInspectionId = localInspectionId !== undefined ? localInspectionId : inspectionSessionId ?? null;
  const inspectionTrigger = useRef<HTMLElement | null>(null);
  const inspectionWasOpen = useRef(false);

  useEffect(() => {
    if (activeInspectionId) {
      inspectionWasOpen.current = true;
      return;
    }
    if (inspectionWasOpen.current) {
      inspectionWasOpen.current = false;
      if (inspectionTrigger.current?.isConnected) inspectionTrigger.current.focus();
      else document.querySelector<HTMLElement>("[data-confirm-focus-fallback]")?.focus();
      inspectionTrigger.current = null;
    }
  }, [activeInspectionId]);

  function inspectSession(sessionId: string, trigger?: HTMLButtonElement) {
    inspectionTrigger.current = trigger ?? null;
    if (onInspectSession) onInspectSession(sessionId);
    else setLocalInspectionId(sessionId);
  }

  function closeInspection() {
    if (onCloseInspection) {
      setLocalInspectionId(undefined);
      onCloseInspection();
    } else setLocalInspectionId(null);
  }

  function openInspectionScreen(session: Session, choice?: ScreenChoice) {
    closeInspection();
    setFound(session);
    void openScreen(session.id, choice);
  }

  function openWorkbench(sessionId: string) {
    setError(undefined);
    setOk(undefined);
    setWorkbench(sessionId);
  }

  function openInspectionWorkbench(session: Session) {
    closeInspection();
    setView("live");
    setFound(session);
    openWorkbench(session.id);
  }

  function openTerminal(sessionId: string) {
    setError(undefined);
    setOk(undefined);
    setTerminal(sessionId);
  }

  function openInspectionTerminal(session: Session) {
    closeInspection();
    setView("live");
    setFound(session);
    openTerminal(session.id);
  }

  const load = useCallback(() => {
    setPendingLoading(true);
    setPending(undefined);
    api.request<Page<Session>>("GET", "/sessions?status=pending_approval")
      .then((result) => {
        setPending(result);
        setFound((current) => current ?? result.items[0]);
        setLookup((current) => current || result.items[0]?.id || "");
        setError(undefined);
      })
      .catch((err: unknown) => { setPending(undefined); setError(err); })
      .finally(() => setPendingLoading(false));
  }, [api]);
  useEffect(load, [load]);

  const findById = useCallback(async (id: string) => {
    setLookup(id);
    setFound(undefined);
    setScreen(undefined);
    discardSshTicket();
    setError(undefined);
    try {
      setFound(await api.request<Session>("GET", sessionPath(id)));
    } catch (err) {
      setError(err);
    }
  }, [api, discardSshTicket]);

  // A 409 on an action of the session shown says the session is no longer what the page shows: it
  // was ended or expired elsewhere (ADR-0134 recette: the detail stayed "Active" while the Broker
  // refused the injection). The session is read again, so its status and its buttons are the true
  // ones, and the page says why nothing was done.
  const refreshAfterConflict = useCallback(async (sessionId: string, err: unknown): Promise<Session | undefined> => {
    if (!(err instanceof ApiError) || err.status !== 409) return undefined;
    try {
      const fresh = await api.request<Session>("GET", sessionPath(sessionId));
      setFound((current) => (current && current.id === sessionId ? fresh : current));
      if (fresh.status !== "active") {
        setScreen(undefined);
        setError(new Error(t("sessions.detail.noLongerActive", { id: sessionId })));
      }
      return fresh;
    } catch {
      // The session cannot be read again: the conflict already shown stays the message.
      return undefined;
    }
  }, [api, t]);

  useEffect(() => {
    if (!requestedSessionId) return;
    setView("live");
    void findById(requestedSessionId);
    onSessionLookupComplete?.();
  }, [findById, onSessionLookupComplete, requestedSessionId]);

  function selectPending(session: Session) {
    discardSshTicket();
    // The approval list is already scoped to this caller. Do not make an additional GET that
    // would cross the distinct session-read policy boundary for a pending approval.
    setFound(session);
    setLookup(session.id);
    setScreen(undefined);
    setError(undefined);
    setOk(undefined);
  }

  function find(e: FormEvent) {
    e.preventDefault();
    void findById(lookup);
  }

  async function openSshTicket(sessionId: string) {
    if (sshTicketBusyRef.current) return;
    sshTicketBusyRef.current = true;
    setSshTicketBusy(true);
    discardSshTicket();
    const generation = sshTicketGeneration.current;
    setError(undefined);
    try {
      const ticket = validSshTicket(await api.request<unknown>("POST", `${sessionPath(sessionId)}/connect`));
      if (!ticket) throw new Error(t("sessions.detail.unexpectedSshTicket"));
      if (generation === sshTicketGeneration.current) setSshTicket({ sessionId, ticket });
    } catch (err) {
      if (generation === sshTicketGeneration.current) setError(err);
    } finally {
      sshTicketBusyRef.current = false;
      setSshTicketBusy(false);
    }
  }

  // The HUD's "Terminer la session" (ADR-0197): the same DELETE as the page's confirmation, with
  // the screen's own confirmation panel; a refusal leaves the screen open and says so.
  async function terminateFromScreen(sessionId: string) {
    try {
      await api.request("DELETE", sessionPath(sessionId));
    } catch (err) {
      void refreshAfterConflict(sessionId, err);
      throw err;
    }
    setError(undefined);
    setOk(t("sessions.decisions.terminated", { id: sessionId }));
    setFound(undefined);
    setScreen(undefined);
    discardSshTicket();
    if (activeInspectionId === sessionId) closeInspection();
    load();
  }

  async function openScreen(sessionId: string, choice?: ScreenChoice) {
    discardSshTicket();
    setError(undefined);
    setOk(undefined);
    setScreen(undefined);
    try {
      const { attach, attachId } = await api.connectScreen(sessionId, choice);
      setScreen((previous) => ({ sessionId, attach, attachId, key: (previous?.key ?? 0) + 1, choice }));
    } catch (err) {
      setError(err);
      void refreshAfterConflict(sessionId, err);
    }
  }

  function askDecision(kind: "approve" | "reject" | "terminate", session: Session) {
    setError(undefined);
    setOk(undefined);
    setDecision({ kind, session });
  }

  async function confirmDecision(): Promise<boolean> {
    if (!decision) return false;
    const { kind, session } = decision;
    const endpoint = kind === "approve" ? `${sessionPath(session.id)}/approve`
      : kind === "reject" ? `${sessionPath(session.id)}/reject` : sessionPath(session.id);
    const method = kind === "terminate" ? "DELETE" : "POST";
    try {
      await api.request(method, endpoint);
      setError(undefined);
      setOk(
        kind === "approve" ? t("sessions.decisions.approved", { id: session.id })
          : kind === "reject" ? t("sessions.decisions.rejected", { id: session.id })
            : t("sessions.decisions.terminated", { id: session.id }),
      );
      setDecision(undefined);
      setFound(undefined);
      setScreen(undefined);
      discardSshTicket();
      if (activeInspectionId === session.id) closeInspection();
      load();
      return true;
    } catch (err) {
      setError(err);
      void refreshAfterConflict(session.id, err);
      return false;
    }
  }

  const pendingCount = pending?.totalItems;
  const pendingCountLabel = pendingLoading ? "…" : error && !pending ? "—" : String(pendingCount ?? 0);

  const header =
    view === "mine"
      ? { title: t("sessions.mine.title"), subtitle: t("sessions.subtitles.mine") }
      : view === "history"
      ? { title: t("sessions.history.title"), subtitle: t("sessions.subtitles.history") }
      : view === "recordings"
        ? { title: t("sessions.titles.recordings"), subtitle: t("sessions.subtitles.recordings") }
        : view === "alerts"
          ? { title: t("sessions.alerts.title"), subtitle: t("sessions.subtitles.alerts") }
          : view === "reviews"
            ? { title: t("sessions.reviews.title"), subtitle: t("sessions.subtitles.reviews") }
            : view === "commands"
            ? { title: t("sessions.commandReviews.title"), subtitle: t("sessions.subtitles.commands") }
            : { title: t("sessions.title"), subtitle: t("sessions.subtitles.live") };

  const exportAction = (
    <Button type="button" variant="secondary" disabled title={t("sessions.exportUnavailable")}>
      <Download size={16} aria-hidden="true" />
      {t(`sessions.exports.${view}`)}
    </Button>
  );

  // What is shown beside the queue takes the width of the page.
  const wide = Boolean(screen || (found && (workbench === found.id || terminal === found.id)));

  return (
    <AdminPage
      title={header.title}
      subtitle={header.subtitle}
      actions={
        view === "live" ? (
          <>
            {exportAction}
            <GatedButton capability="sessions.create" extraAllowed={can("sessions.createOnBehalf")} variant="primary" onClick={() => { setView("live"); setRequestFormOpen(true); }}>{t("sessions.live.newRequest")}</GatedButton>
          </>
        ) : exportAction
      }
    >
      <Notice error={decision ? undefined : error} ok={decision ? undefined : ok} />

      <div data-slot="reference-metrics" className={referenceMetricsClass} role="group" aria-label={t("sessions.metrics.aria")}>
        {view === "live" ? (
          <>
            <ReferenceMetric label={t("sessions.metrics.active")} detail={t("sessions.metrics.activeDetail")} />
            <ReferenceMetric label={t("sessions.metrics.recordedToday")} detail={t("sessions.metrics.recordedTodayDetail")} />
            <ReferenceMetric label={t("sessions.metrics.averageDuration")} detail={t("sessions.metrics.averageDurationDetail")} />
            <ReferenceMetric label={t("sessions.metrics.interrupted")} detail={t("sessions.metrics.interruptedDetail")} />
          </>
        ) : null}
        {view === "history" ? (
          <>
            <ReferenceMetric label={t("sessions.metrics.last30Days")} detail={t("sessions.metrics.last30DaysDetail")} />
            <ReferenceMetric label={t("sessions.metrics.recordings")} detail={t("sessions.metrics.recordingsDetail")} />
            <ReferenceMetric label={t("sessions.metrics.averageDuration")} detail={t("sessions.metrics.averageDurationDetail")} />
            <ReferenceMetric label={t("sessions.metrics.interrupted")} detail={t("sessions.metrics.interruptedDetail")} />
          </>
        ) : null}
        {view === "recordings" ? (
          <>
            <ReferenceMetric label={t("sessions.metrics.recordings")} detail={t("sessions.metrics.recordingsDetail")} />
            <ReferenceMetric label={t("sessions.metrics.totalDuration")} detail={t("sessions.metrics.totalDurationDetail")} />
            <ReferenceMetric label={t("sessions.metrics.integrity")} detail={t("sessions.metrics.integrityDetail")} />
            <ReferenceMetric label={t("sessions.metrics.expiringSoon")} detail={t("sessions.metrics.expiringSoonDetail")} />
          </>
        ) : null}
        {view === "alerts" ? (
          <>
            <ReferenceMetric label={t("sessions.metrics.alertsUnhandled")} value={alertSummary?.unacknowledged_count} detail={alertSummary ? t("sessions.metrics.alertsSnapshot", { date: new Date(alertSummary.as_of).toLocaleString(i18n.language) }) : t("sessions.metrics.alertsUnavailable")} />
            <ReferenceMetric label={t("sessions.metrics.alertsCritical")} value={alertSummary?.by_severity.critical} detail={t("sessions.metrics.alertsSeverityDetail")} />
            <ReferenceMetric label={t("sessions.metrics.alertsHigh")} value={alertSummary?.by_severity.high} detail={t("sessions.metrics.alertsSeverityDetail")} />
            <ReferenceMetric label={t("sessions.metrics.alertsDurable")} value={alertSummary ? (alertSummary.durable ? t("sessions.alerts.storage.postgres") : t("sessions.alerts.storage.memory")) : undefined} detail={t("sessions.metrics.alertsDurableDetail")} />
          </>
        ) : null}
      </div>

      <Tabs value={view} onValueChange={(next) => setView(next as View)} className={`${referenceTabsClass} ${sessionTabsClass}`}>
        <TabsList aria-label={t("sessions.tabs.aria")}>
          <TabsTrigger value="live" aria-label={t("sessions.tabs.live")}>
            {t("sessions.tabs.live")}
            <span className={referenceTabCountClass}>{pendingCountLabel}</span>
          </TabsTrigger>
          <TabsTrigger value="mine">{t("sessions.tabs.mine")}</TabsTrigger>
          <TabsTrigger value="history">{t("sessions.tabs.history")}</TabsTrigger>
          {recordingsShown ? <TabsTrigger value="recordings">{t("sessions.tabs.recordings")}</TabsTrigger> : null}
          <TabsTrigger value="alerts" aria-label={t("sessions.tabs.alerts")}>
            {t("sessions.tabs.alerts")}
            {alertSummary && alertSummary.unacknowledged_count > 0 ? <Badge tone="warning" className={alertTabBadgeClass}>{alertSummary.unacknowledged_count}</Badge> : null}
          </TabsTrigger>
          {reviewsShown ? <TabsTrigger value="reviews">{t("sessions.tabs.reviews")}</TabsTrigger> : null}
          {commandsShown ? <TabsTrigger value="commands">{t("sessions.tabs.commands")}</TabsTrigger> : null}
        </TabsList>

        <TabsContent value="live">
          <div data-slot="sessions-live-workspace" data-screen={wide ? "true" : undefined} className={workspaceClass}>
            <section data-slot="sessions-live-queue" className={queueClass} aria-labelledby="sessions-live-queue-title">
              <div className={panelHeadingClass}>
                <div>
                  <h3 id="sessions-live-queue-title">{t("sessions.live.queueTitle")}</h3>
                  <p>{pendingLoading ? t("sessions.pending.loading") : t("sessions.live.queueCount", { count: pendingCount ?? 0 })}</p>
                </div>
              </div>
              <Form className={searchClass} onSubmit={find} aria-label={t("sessions.lookup.formAria")}>
                <Label htmlFor="session-lookup">{t("sessions.lookup.identifier")}</Label>
                <div className={searchRowClass}>
                  <Input
                    id="session-lookup"
                    type="search"
                    value={lookup}
                    onChange={(e) => setLookup(e.target.value)}
                    placeholder={t("sessions.live.searchPlaceholder")}
                    required
                  />
                  <Button type="submit" variant="primary">{t("sessions.lookup.show")}</Button>
                </div>
              </Form>
              <div className={listClass} aria-label={t("sessions.live.queueAria")}>
                {pendingLoading ? <p className={listStateClass} role="status">{t("sessions.pending.loading")}</p> : null}
                {!pendingLoading && !error && pending?.items.length === 0 ? <p className={listStateClass}>{t("sessions.pending.empty")}</p> : null}
                {!pendingLoading && pending?.items.map((session) => (
                  <Button
                    variant="ghost"
                    key={session.id}
                    className={itemClass}
                    aria-current={found?.id === session.id ? "true" : undefined}
                    aria-label={t("sessions.live.selectRequestAria", { requester: pendingRequester(session.requestedBy), account: session.privilegedAccountId })}
                    onClick={() => selectPending(session)}
                  >
                    <span className={itemTopClass}>
                      <strong>{pendingRequester(session.requestedBy)}</strong>
                      <Badge className={referencePillClass}>{session.protocol.toUpperCase()}</Badge>
                    </span>
                    <span className={itemAccountClass}>{session.privilegedAccountId}</span>
                    <OnBehalfNote session={session} person={pendingRequester} />
                    <span className={itemMetaClass}>
                      <code>{session.id}</code>
                      <time dateTime={session.expiresAt}>{formatExpiry(session.expiresAt, i18n.language)}</time>
                    </span>
                  </Button>
                ))}
              </div>
              {pending?.truncated ? <p className={truncatedClass}>{t("sessions.pending.truncated")}</p> : null}
            </section>

            <section className={detailClass(wide)} aria-labelledby="sessions-live-detail-title">
              {found ? (
                <>
                  <header className={detailHeadingClass}>
                    <div>
                      <h3 id="sessions-live-detail-title">{found.privilegedAccountId}</h3>
                      <p>{found.requestedBy} <span aria-hidden="true">/</span> {found.protocol.toUpperCase()} <span aria-hidden="true">/</span> <code>{found.id}</code></p>
                      <OnBehalfNote session={found} />
                    </div>
                    <StatusBadge status={found.status} />
                  </header>
                  <SessionDetail session={found} onOpenScreen={openScreen} onOpenWorkbench={openWorkbench} onOpenTerminal={openTerminal} onConnectSsh={openSshTicket} connectingSsh={sshTicketBusy} sshTicket={sshTicket} onHideSshTicket={discardSshTicket} onTerminate={askDecision.bind(null, "terminate")} onConflict={(err) => void refreshAfterConflict(found.id, err)} />
                  {found.status === "pending_approval" ? (
                    // The Broker's rule (decide): neither the requester nor the person the session is for
                    // approves the request (ADR-0207),
                    // and may only withdraw a break-glass one. The page offers what the caller may
                    // do and nothing else; an unknown caller sees both, and the Broker decides.
                    isSessionParty(found, who?.sub) ? (
                      <div className={decisionActionsClass}>
                        <p data-slot="hint" className={hintClass}>{t(found.requestedBy === who?.sub ? "sessions.pending.ownRequest" : "sessions.pending.partyRequest")}</p>
                        {found.breakGlass ? (
                          <Button variant="danger" aria-label={t("sessions.pending.withdrawAria", { id: found.id })} onClick={() => askDecision("reject", found)}>{t("sessions.pending.withdraw")}</Button>
                        ) : null}
                      </div>
                    ) : (
                      <div className={decisionActionsClass}>
                        <GatedButton capability="sessions.approve" variant="primary" aria-label={t("sessions.pending.approveAria", { id: found.id })} onClick={() => askDecision("approve", found)}>{t("sessions.pending.approve")}</GatedButton>
                        <GatedButton capability="sessions.approve" variant="danger" aria-label={t("sessions.pending.rejectAria", { id: found.id })} onClick={() => askDecision("reject", found)}>{t("sessions.pending.reject")}</GatedButton>
                      </div>
                    )
                  ) : null}
                  {workbench === found.id && found.status === "active" ? <WorkbenchPanel key={found.id} sessionId={found.id} onClose={() => setWorkbench(undefined)} /> : null}
                  {terminal === found.id && found.status === "active" ? <Suspense fallback={<p role="status">{t("terminal.connecting")}</p>}><TerminalPanel key={found.id} sessionId={found.id} onClose={() => setTerminal(undefined)} /></Suspense> : null}
                  {screen ? (
                    <ScreenViewer
                      key={screen.key}
                      attach={screen.attach}
                      requestTicket={() => api.screenAttachTicket(screen.sessionId, screen.attachId)}
                      onReconnect={() => openScreen(screen.sessionId, screen.choice)}
                      onClose={() => setScreen(undefined)}
                      hud={found.protocol === "rdp" || found.protocol === "vnc" ? {
                        account: found.privilegedAccountId,
                        protocol: found.protocol,
                        expiresAt: found.expiresAt,
                        onTerminate: () => terminateFromScreen(found.id),
                      } : undefined}
                    />
                  ) : null}
                </>
              ) : (
                <div className={emptyClass}>
                  <span className={emptyIconClass}><Search size={20} /></span>
                  <h3 id="sessions-live-detail-title">{t("sessions.live.selectTitle")}</h3>
                  <p>{t("sessions.live.selectDescription")}</p>
                </div>
              )}
            </section>
          </div>

          {!pendingLoading ? <ActiveSessions onInspect={inspectSession} /> : null}

          <Modal
            open={requestFormOpen}
            onOpenChange={setRequestFormOpen}
            title={t("sessions.request.title")}
            description={t("sessions.live.requestModalDescription")}
            className={requestAccessDialogClass}
          >
            <SessionRequest onDone={(session) => {
              setLookup(session.id);
              setFound(session);
              setScreen(undefined);
              setRequestFormOpen(false);
              setOk(requestOutcome(session, t));
              load();
            }} onCancel={() => setRequestFormOpen(false)} />
          </Modal>
        </TabsContent>
        {/* ADR-0161: a session opened from one's own list is shown where every session is acted on. */}
        <TabsContent value="mine"><MySessions onOpen={(id) => { setView("live"); void findById(id); }} /></TabsContent>
        <TabsContent value="history"><SessionHistory /></TabsContent>
        <TabsContent value="recordings">
          <SessionRecordings onOpenRecording={onOpenRecording ?? setReplaySessionId} />
          {!onOpenRecording && replaySessionId ? (
            <div>
              <RecordingPanel key={replaySessionId} requestedSessionId={replaySessionId} />
            </div>
          ) : null}
        </TabsContent>
        <TabsContent value="alerts"><SessionAlerts onSummaryChange={setAlertSummary} /></TabsContent>
        {reviewsShown ? <TabsContent value="reviews"><BreakGlassReviews /></TabsContent> : null}
        {commandsShown ? <TabsContent value="commands"><SessionCommandReviews /></TabsContent> : null}
      </Tabs>
      <SessionInspectionDrawer
        sessionId={activeInspectionId ?? null}
        onClose={closeInspection}
        onOpenScreen={openInspectionScreen}
        onOpenWorkbench={openInspectionWorkbench}
        onOpenTerminal={openInspectionTerminal}
        onTerminate={askDecision.bind(null, "terminate")}
        onConflict={refreshAfterConflict}
        onOpenRecording={(sessionId) => {
          closeInspection();
          if (onOpenRecording) onOpenRecording(sessionId);
          else { setReplaySessionId(sessionId); setView("recordings"); }
        }}
        onOpenAlerts={() => { closeInspection(); setView("alerts"); }}
        onOpenReviews={() => { closeInspection(); setView("reviews"); }}
      />
      {decision ? (
        <AppConfirmDialog
          cancelLabel={t("common.actions.cancel")}
          workingLabel={t("common.actions.working")}
          title={
            decision.kind === "approve" ? t("sessions.confirm.approveTitle")
              : decision.kind === "reject" ? t("sessions.confirm.rejectTitle")
                : t("sessions.confirm.terminateTitle")
          }
          description={decision.kind === "terminate"
            ? t("sessions.confirm.terminateBody", { id: decision.session.id })
            : t("sessions.confirm.decideBody", {
              kind: decision.session.breakGlass ? t("sessions.confirm.emergency") : t("sessions.confirm.access"),
              id: decision.session.id,
              requester: requesterText(decision.session, t),
              account: decision.session.privilegedAccountId,
              justification: decision.session.justification,
              ticket: decision.session.ticket ?? t("sessions.confirm.none"),
              expiresAt: decision.session.expiresAt,
            })}
          confirmLabel={
            decision.kind === "approve" ? t("sessions.confirm.approve")
              : decision.kind === "reject" ? t("sessions.confirm.reject")
                : t("sessions.confirm.terminate")
          }
          danger={decision.kind !== "approve"}
          error={error instanceof ApiError ? `${error.status} — ${error.message}` : error ? String((error as Error)?.message ?? error) : undefined}
          onCancel={() => setDecision(undefined)}
          onConfirm={confirmDecision}
        />
      ) : null}
    </AdminPage>
  );
}
