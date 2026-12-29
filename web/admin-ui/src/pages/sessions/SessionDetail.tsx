import { useState } from "react";
import { Button, FormField, Select, detailListClass, formActionsClass, hintClass } from "@openbastion/ui";
import { ScreenChannel, ScreenChoice, ScreenColorDepth, Session, SshTicket, ApiError, isSessionParty, sessionHolder } from "../../shared/api";
import { NativeDatabaseClient, SessionTicketPanel, hasNativeDatabaseClient } from "@openbastion/ui";
import { useAppTranslation } from "../../shared/i18n";
import { SecretInjection } from "./SecretInjection";
import { ShadowObservation } from "./ShadowObservation";
import { TakeoverControl } from "./TakeoverControl";
import { GatedButton } from "../../shared/ui/GatedButton";
import { screenChoiceClass } from "./sessions-classes";
import { useDirectoryDisplayNames } from "./useDirectoryDisplayNames";
import { useSignedIn } from "../../shared/session";
import { isDatabase } from "../../shared/protocols";

// The attached screen of the session being looked at: each connection is another attach, and the
// key restarts the viewer on the new one.
export interface AttachedScreen {
  sessionId: string;
  attach: string;
  attachId: string;
  key: number;
  // The screen it was opened with (ADR-0132), asked again on a reconnection.
  choice?: ScreenChoice;
}

// One session, as its identifier returns it: what it is, what it carries, and what its status
// allows — opening a graphical screen (ADR-0071), typing the session-bound Vault secret (ADR-0097),
// or terminating the session.
export function SessionDetail({
  session,
  onOpenScreen,
  onOpenWorkbench,
  onOpenTerminal,
  onConnectSsh,
  connectingSsh = false,
  sshTicket,
  onHideSshTicket,
  onTerminate,
  onConflict,
  actionsClassName,
}: {
  session: Session;
  onOpenScreen: (sessionId: string, choice?: ScreenChoice) => void;
  onOpenWorkbench: (sessionId: string) => void;
  onOpenTerminal: (sessionId: string) => void;
  onConnectSsh?: (sessionId: string) => void;
  connectingSsh?: boolean;
  sshTicket?: { sessionId: string; ticket: SshTicket };
  onHideSshTicket?: () => void;
  onTerminate: (session: Session) => void;
  // An action refused because the session changed elsewhere (409): the page reads it again.
  onConflict?: (err: unknown) => void;
  actionsClassName?: string;
}) {
  const { t, i18n } = useAppTranslation();
  const { who, api } = useSignedIn();
  // People by name where the directory allows it (ADR-0214), else by their stable ID.
  const person = useDirectoryDisplayNames([session.requestedBy, session.onBehalfOf ?? "", session.decidedBy ?? ""], session.id);
  // The Broker gives the screen to the holder only (POST /connect), and lets the holder and whoever
  // opened the session for them end it without a policy (ADR-0017, ADR-0207); anyone else needs
  // session-terminate.
  const isHolder = Boolean(who?.sub) && who?.sub === sessionHolder(session);
  const unknownCaller = !who?.sub;
  // The operator's screen choice for an RDP session (ADR-0132). The page does not know the
  // account's profile — an operator may not read the account — so "Account default" sends nothing
  // and the Broker refuses, with 403, a choice the profile does not allow.
  const [channel, setChannel] = useState<ScreenChannel | "">("");
  const [colorDepth, setColorDepth] = useState<ScreenColorDepth | 0>(0);
  const mayOpen = isHolder || unknownCaller;
  return (
    <>
      <dl data-slot="detail-list" className={detailListClass} aria-label={t("sessions.detail.aria")}>
        <dt>{t("sessions.columns.protocol")}</dt>
        <dd>{session.protocol}</dd>
        <dt>{t("sessions.columns.requester")}</dt>
        <dd>{person(session.requestedBy)}</dd>
        {session.onBehalfOf ? (
          <>
            <dt>{t("sessions.detail.onBehalfOf")}</dt>
            <dd>{person(session.onBehalfOf)}</dd>
          </>
        ) : null}
        <dt>{t("sessions.columns.account")}</dt>
        <dd>{session.privilegedAccountId}</dd>
        <dt>{t("sessions.columns.justification")}</dt>
        <dd>{session.justification}</dd>
        <dt>{t("sessions.detail.end")}</dt>
        <dd><time dateTime={session.expiresAt}>{new Date(session.expiresAt).toLocaleString(i18n.language)}</time></dd>
        {session.ticket ? (
          <>
            <dt>{t("sessions.columns.ticket")}</dt>
            <dd>
              <code>{session.ticket}</code>
            </dd>
          </>
        ) : null}
        {session.decidedAt ? (
          <>
            <dt>{t("sessions.detail.decidedAt")}</dt>
            <dd><time dateTime={session.decidedAt}>{new Date(session.decidedAt).toLocaleString(i18n.language)}</time></dd>
          </>
        ) : null}
        {session.approvalRequired ? (
          <>
            <dt>{t("sessions.detail.approval")}</dt>
            <dd>{session.decidedBy ? t("sessions.detail.decidedBy", { who: person(session.decidedBy) }) : t("sessions.detail.pending")}</dd>
          </>
        ) : null}
        {session.breakGlass ? (
          <>
            <dt>{t("sessions.detail.emergency")}</dt>
            <dd>{session.decidedBy ? t("sessions.detail.emergencyDecidedBy", { who: person(session.decidedBy) }) : t("sessions.detail.emergencyYes")}</dd>
          </>
        ) : null}
      </dl>
      {session.status === "active" ? (
        <>
          <SecretInjection session={session} onConflict={onConflict} />
          <ShadowObservation session={session} />
          {import.meta.env.VITE_SESSION_TAKEOVER_ENABLED === "true" ? <TakeoverControl session={session} /> : null}
          {session.protocol === "rdp" && mayOpen ? (
            <fieldset className={screenChoiceClass} aria-describedby={`screen-choice-hint-${session.id}`}>
              <legend>{t("screen.choice.label")}</legend>
              <FormField id={`screen-choice-channel-${session.id}`} label={t("screen.choice.channel")}>
                <Select value={channel} onChange={(e) => setChannel(e.target.value as ScreenChannel | "")}>
                  <option value="">{t("screen.choice.accountDefault")}</option>
                  <option value="graphics">{t("screen.channel.graphics")}</option>
                  <option value="bitmap">{t("screen.channel.bitmap")}</option>
                </Select>
              </FormField>
              <FormField id={`screen-choice-depth-${session.id}`} label={t("screen.choice.colorDepth")}>
                <Select value={String(colorDepth)} onChange={(e) => setColorDepth(Number(e.target.value) as ScreenColorDepth | 0)}>
                  <option value="0">{t("screen.choice.accountDefault")}</option>
                  <option value="16">{t("screen.depth.d16")}</option>
                  <option value="32">{t("screen.depth.d32")}</option>
                </Select>
              </FormField>
              <p data-slot="hint" className={hintClass} id={`screen-choice-hint-${session.id}`}>{t("screen.choice.hint")}</p>
            </fieldset>
          ) : null}
          <div data-slot="form-actions" className={actionsClassName ? `${formActionsClass} ${actionsClassName}` : formActionsClass}>
            {session.protocol === "ssh" && isHolder && onConnectSsh ? (
              <Button variant="primary" disabled={connectingSsh || sshTicket?.sessionId === session.id} onClick={() => onConnectSsh(session.id)}>{connectingSsh ? t("sessions.detail.connectingSsh") : t("sessions.detail.connectSsh")}</Button>
            ) : null}
            {session.protocol === "vnc" || session.protocol === "rdp" ? (
              <span title={mayOpen ? undefined : t("sessions.detail.screenRequesterOnly")}>
                <Button
                  variant="primary"
                  disabled={!mayOpen}
                  onClick={() => onOpenScreen(session.id, session.protocol === "rdp" ? screenChoice(channel, colorDepth) : undefined)}
                >
                  {t("sessions.detail.openScreen")}
                </Button>
              </span>
            ) : null}
            {isDatabase(session.protocol) ? (
              <span title={mayOpen ? undefined : t("workbench.requesterOnly")}>
                <Button variant="primary" disabled={!mayOpen} onClick={() => onOpenWorkbench(session.id)}>{t("workbench.open")}</Button>
              </span>
            ) : null}
            {session.protocol === "kubernetes" ? (
              <span title={mayOpen ? undefined : t("terminal.requesterOnly")}>
                <Button variant="primary" disabled={!mayOpen} onClick={() => onOpenTerminal(session.id)}>{t("terminal.open")}</Button>
              </span>
            ) : null}
            <GatedButton capability="sessions.terminate" extraAllowed={isSessionParty(session, who?.sub)} variant="danger" onClick={() => onTerminate(session)}>
              {t("sessions.detail.terminate")}
            </GatedButton>
          </div>
        </>
      ) : null}
      {session.status === "active" && hasNativeDatabaseClient(session.protocol) && mayOpen ? (
        <NativeDatabaseClient
          key={session.id}
          request={() => api.connectNativeDatabase(session.id)}
          describe={(problem) => {
            if (!(problem instanceof ApiError)) return t("workbench.refused");
            return problem.status === 409 && problem.message.includes("native database clients") ? t("workbench.native.disabled") : `${problem.status} — ${problem.message}`;
          }}
          labels={{
            open: t("workbench.native.open"),
            opening: t("workbench.native.opening"),
            title: t("workbench.native.title"),
            intro: t("workbench.native.intro"),
            command: t("workbench.native.command"),
            host: t("workbench.native.host"),
            port: t("workbench.native.port"),
            user: t("workbench.native.user"),
            database: t("workbench.native.database"),
            password: t("workbench.native.password"),
            until: t("workbench.native.until"),
            once: t("workbench.native.once"),
            engines: {
              postgresql: { certificate: t("workbench.native.engines.postgresql.certificate"), software: t("workbench.native.engines.postgresql.software") },
              mysql: { certificate: t("workbench.native.engines.mysql.certificate"), software: t("workbench.native.engines.mysql.software") },
              mongodb: { certificate: t("workbench.native.engines.mongodb.certificate"), software: t("workbench.native.engines.mongodb.software") },
              sqlserver: { certificate: t("workbench.native.engines.sqlserver.certificate"), software: t("workbench.native.engines.sqlserver.software") },
              redis: { certificate: t("workbench.native.engines.redis.certificate"), software: t("workbench.native.engines.redis.software") },
            },
            invalid: t("workbench.native.invalid"),
            hide: t("workbench.native.hide"),
          }}
          locale={i18n.language}
          detailsClassName={detailListClass}
        />
      ) : null}
      {session.status === "active" && sshTicket?.sessionId === session.id ? (
        <SessionTicketPanel
          sessionId={session.id}
          ticket={sshTicket.ticket}
          labels={{
            title: t("sessions.ticket.title"),
            intro: (id) => t("sessions.ticket.intro", { id }),
            command: t("sessions.ticket.command"),
            password: t("sessions.ticket.password"),
            until: t("sessions.ticket.until"),
            once: t("sessions.ticket.once"),
            hide: t("sessions.ticket.hide"),
            transfers: {
              title: t("sessions.ticket.transfers.title"),
              intro: t("sessions.ticket.transfers.intro"),
              sftp: t("sessions.ticket.transfers.sftp"),
              scpUp: t("sessions.ticket.transfers.scpUp"),
              scpDown: t("sessions.ticket.transfers.scpDown"),
              rsync: t("sessions.ticket.transfers.rsync"),
              file: t("sessions.ticket.transfers.file"),
              path: t("sessions.ticket.transfers.path"),
              folder: t("sessions.ticket.transfers.folder"),
              kept: t("sessions.ticket.transfers.kept"),
            },
          }}
          locale={i18n.language}
          detailsClassName={detailListClass}
          onDone={onHideSshTicket ?? (() => undefined)}
        />
      ) : null}
    </>
  );
}

// The choice as the Gateway takes it: only what was chosen, nothing for "Account default".
export function screenChoice(channel: ScreenChannel | "", colorDepth: ScreenColorDepth | 0): ScreenChoice | undefined {
  const choice: ScreenChoice = {};
  if (channel) choice.channel = channel;
  if (colorDepth) choice.colorDepth = colorDepth;
  return choice.channel || choice.colorDepth ? choice : undefined;
}
