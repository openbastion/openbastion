import { FormEvent, useCallback, useEffect, useRef, useState } from "react";
import { sign } from "@openbastion/auth-ui";
import { Button, Form, FormField, Input, Select, Textarea, hintClass, panelClass, surfaceClass } from "@openbastion/ui";
import { ApiError, SecretActionStepUpChallenge, Session, sessionPath, sessionHolder } from "../../shared/api";
import { useSignedIn } from "../../shared/session";
import { useAppTranslation } from "../../shared/i18n";
import { ScreenViewer } from "../screen/ScreenViewer";

interface TakeoverRequestView {
  id: string;
  sessionId: string;
  adminUserId: string;
  requesterUserId: string;
  protocol: "rdp" | "vnc";
  mode: "shared" | "exclusive";
  status: "pending_consent" | "notification_required" | "approved" | "rejected" | "active" | "ended" | "expired" | "revoked";
  consentMode: "explicit" | "notification_only";
  justification: string;
  ticketReference: string;
  durationMinutes: number;
}

// The most any account allows; its own policy can be shorter (ADR-0206), and the server enforces both.
const CEILING_MINUTES = 15;

interface TakeoverChallenge extends SecretActionStepUpChallenge { max_duration_minutes?: number }
interface ActiveChallenge extends SecretActionStepUpChallenge { expiresAt: number; maxMinutes: number }
type MFAProof = { factor: "totp"; totp_code: string } | { factor: "webauthn"; webauthn_response: Record<string, unknown> };

function errorText(error: unknown): string {
  return error instanceof ApiError ? `${error.status} — ${error.message}` : String((error as Error)?.message ?? error);
}

export function TakeoverControl({ session }: { session: Session }) {
  const { t } = useAppTranslation();
  const { api, who } = useSignedIn();
  const [challenge, setChallenge] = useState<ActiveChallenge>();
  const [request, setRequest] = useState<TakeoverRequestView | null>(null);
  const [code, setCode] = useState("");
  const [justification, setJustification] = useState("");
  const [ticketReference, setTicketReference] = useState("");
  const [mode, setMode] = useState<"shared" | "exclusive">("shared");
  const [duration, setDuration] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [notice, setNotice] = useState<string>();
  const [attach, setAttach] = useState<{ path: string; ticket: string }>();
  const inFlight = useRef(false);

  const refreshRequest = useCallback(async () => {
    const raw = await api.request<unknown>("GET", `${sessionPath(session.id)}/takeover-requests`);
    if (!raw || typeof raw !== "object") return;
    const envelope = raw as Record<string, unknown>;
    if (envelope.request === null) { setRequest(null); return; }
    const value = envelope.request as TakeoverRequestView | undefined;
    if (value?.sessionId === session.id && value.adminUserId === who?.sub) setRequest(value);
  }, [api, session.id, who?.sub]);

  useEffect(() => {
    if (session.status !== "active" || (session.protocol !== "rdp" && session.protocol !== "vnc") ||
        !who?.sub || who.sub === sessionHolder(session)) return;
    let disposed = false;
    void refreshRequest().catch((err) => { if (!disposed) setError(errorText(err)); });
    return () => { disposed = true; };
  }, [refreshRequest, session.protocol, session.requestedBy, session.onBehalfOf, session.status, who?.sub]);

  useEffect(() => {
    if (!request || ["rejected", "ended", "expired", "revoked"].includes(request.status)) return;
    const interval = window.setInterval(() => { void refreshRequest().catch((err) => setError(errorText(err))); }, 2000);
    return () => window.clearInterval(interval);
  }, [refreshRequest, request?.id, request?.status]);

  if (session.status !== "active" || (session.protocol !== "rdp" && session.protocol !== "vnc") ||
      !who?.sub || who.sub === sessionHolder(session)) return null;

  async function begin() {
    if (inFlight.current) return;
    inFlight.current = true; setBusy(true); setError(undefined); setNotice(undefined);
    try {
      const result = await api.request<TakeoverChallenge>("POST", `${sessionPath(session.id)}/takeover-step-up`);
      if (!result?.challenge || result.expires_in !== 120 || !Array.isArray(result.factors) ||
          !result.factors.every((factor) => factor === "totp" || factor === "webauthn")) {
        throw new Error(t("sessions.takeover.invalidChallenge"));
      }
      const maxMinutes = result.max_duration_minutes ?? CEILING_MINUTES;
      if (!Number.isInteger(maxMinutes) || maxMinutes < 1 || maxMinutes > CEILING_MINUTES) throw new Error(t("sessions.takeover.invalidChallenge"));
      setChallenge({ ...result, expiresAt: Date.now() + result.expires_in * 1000, maxMinutes });
      setDuration(String(maxMinutes));
      setCode("");
    } catch (err) { setError(errorText(err)); }
    finally { inFlight.current = false; setBusy(false); }
  }

  async function submitProof(proof: MFAProof) {
    if (!challenge) return;
    if (Date.now() >= challenge.expiresAt) {
      setChallenge(undefined); setError(t("sessions.takeover.challengeExpired")); return;
    }
    setBusy(true); setError(undefined);
    try {
      const raw = await api.request<unknown>("POST", `${sessionPath(session.id)}/takeover-requests`, {
        mode, justification, ticketReference, durationMinutes: Number(duration),
        mfaProof: { challenge: challenge.challenge, ...proof },
      });
      if (!raw || typeof raw !== "object") throw new Error(t("sessions.takeover.invalidRequest"));
      setRequest(raw as TakeoverRequestView);
      setChallenge(undefined); setCode("");
      setNotice(t("sessions.takeover.requestSubmitted"));
    } catch (err) { setError(errorText(err)); }
    finally { setBusy(false); }
  }

  async function submitTOTP(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!/^\d{6,8}$/.test(code) || inFlight.current) return;
    const value = code; setCode(""); inFlight.current = true;
    try { await submitProof({ factor: "totp", totp_code: value }); }
    finally { inFlight.current = false; }
  }

  async function useSecurityKey() {
    if (!challenge?.webauthn || inFlight.current) return;
    inFlight.current = true;
    try {
      const assertion = await sign(challenge.webauthn, undefined);
      await submitProof({ factor: "webauthn", webauthn_response: assertion });
    } catch (err) { setError(errorText(err)); }
    finally { inFlight.current = false; setBusy(false); }
  }

  async function start() {
    if (!request || request.status !== "approved" || inFlight.current) return;
    inFlight.current = true; setBusy(true); setError(undefined); setNotice(undefined);
    try {
      // Like connectScreen: the answer sets the one-use cookie the WebSocket needs, and a browser
      // ignores it on a call made with credentials "omit".
      const result = await api.request<{ attach: string; ticket: string; expiresAt: string }>("POST", `${sessionPath(session.id)}/takeover-requests/${request.id}/attach`, undefined, "same-origin");
      if (!result || typeof result.attach !== "string" || !result.attach.startsWith(`/sessions/${encodeURIComponent(session.id)}/takeover`) || typeof result.ticket !== "string" || result.ticket.length < 32 || !Number.isFinite(Date.parse(result.expiresAt)) || Date.parse(result.expiresAt) <= Date.now()) {
        throw new Error(t("sessions.takeover.invalidAttach"));
      }
      setAttach({ path: result.attach, ticket: result.ticket });
      setRequest({ ...request, status: "active" });
    } catch (err) { setError(errorText(err)); }
    finally { inFlight.current = false; setBusy(false); }
  }

  async function restore(): Promise<boolean> {
    if (!request || inFlight.current) return false;
    inFlight.current = true; setBusy(true); setError(undefined);
    try {
      await api.request<unknown>("POST", `${sessionPath(session.id)}/takeover-requests/${request.id}/restore`, {});
      setRequest({ ...request, status: "ended" });
      setAttach(undefined);
      setNotice(t("sessions.takeover.restored"));
      return true;
    } catch (err) { setError(errorText(err)); return false; }
    finally { inFlight.current = false; setBusy(false); }
  }

  async function reconnect() {
    if (!await restore()) return;
    setAttach(undefined);
    await begin();
  }

  function onScreenPhase(phase: "connecting" | "live" | "ended") {
    if (phase !== "ended") return;
    setAttach(undefined);
    void refreshRequest().catch((err) => setError(errorText(err)));
  }

  const minutes = Number(duration);
  const complete = justification.trim().length >= 10 && ticketReference.trim() !== "" &&
    challenge !== undefined && Number.isInteger(minutes) && minutes >= 1 && minutes <= challenge.maxMinutes;
  const terminal = request && ["rejected", "ended", "expired", "revoked"].includes(request.status);
  return (
    <section className={`${surfaceClass} ${panelClass} takeover-control`} aria-labelledby={`takeover-control-${session.id}`}>
      <h3 id={`takeover-control-${session.id}`}>{t("sessions.takeover.title")}</h3>
      <p data-slot="hint" className={hintClass}>{t("sessions.takeover.description")}</p>
      {!challenge && (!request || terminal) ? <Button type="button" variant="secondary" disabled={busy} onClick={() => void begin()}>{t("sessions.takeover.request")}</Button> : null}
      {challenge ? (
        <div aria-busy={busy}>
          <p data-slot="hint" className={hintClass}>{t("sessions.takeover.stepUpExpires", { seconds: 120 })}</p>
          <FormField id={`takeover-mode-${session.id}`} label={t("sessions.takeover.mode")}>
            <Select value={mode} onChange={(event) => setMode(event.target.value as "shared" | "exclusive")}>
              <option value="shared">{t("sessions.takeover.shared")}</option>
              <option value="exclusive">{t("sessions.takeover.exclusive")}</option>
            </Select>
          </FormField>
          <FormField id={`takeover-duration-${session.id}`} label={t("sessions.takeover.duration", { max: challenge.maxMinutes })} required>
            <Input type="number" inputMode="numeric" min={1} max={challenge.maxMinutes} step={1} value={duration} onChange={(event) => setDuration(event.target.value)} required />
          </FormField>
          <FormField id={`takeover-justification-${session.id}`} label={t("sessions.takeover.justification")} required>
            <Textarea value={justification} maxLength={1024} onChange={(event) => setJustification(event.target.value)} required />
          </FormField>
          <FormField id={`takeover-ticket-${session.id}`} label={t("sessions.takeover.ticketReference")} required>
            <Input value={ticketReference} maxLength={128} onChange={(event) => setTicketReference(event.target.value)} required pattern="[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}" />
          </FormField>
          {challenge.factors.includes("totp") ? (
            <Form onSubmit={submitTOTP} aria-label={t("sessions.takeover.totpForm")}>
              <FormField id={`takeover-totp-${session.id}`} label={t("secondFactor.codeLabel")} required>
                <Input inputMode="numeric" autoComplete="one-time-code" pattern="[0-9]{6,8}" maxLength={8} value={code} disabled={busy} onChange={(event) => setCode(event.target.value.replace(/\D/g, "").slice(0, 8))} />
              </FormField>
              <Button type="submit" variant="primary" disabled={busy || !complete || !/^\d{6,8}$/.test(code)}>{t("sessions.takeover.submit")}</Button>
            </Form>
          ) : null}
          {challenge.factors.includes("webauthn") ? <Button type="button" variant="primary" disabled={busy || !complete} onClick={() => void useSecurityKey()}>{t("secondFactor.useKey")}</Button> : null}
          <Button type="button" variant="ghost" disabled={busy} onClick={() => { setChallenge(undefined); setCode(""); setError(undefined); }}>{t("common.actions.cancel")}</Button>
        </div>
      ) : null}
      {request && terminal && !challenge ? <p role="status">{t("sessions.takeover.status", { status: t(`sessions.takeover.${request.status}`) })}</p> : null}
      {request && !terminal ? (
        <div aria-live="polite">
          <p>{t("sessions.takeover.status", { status: t(`sessions.takeover.${request.status}`) })}</p>
          <p>{t("sessions.takeover.modeStatus", { mode: t(`sessions.takeover.${request.mode}`) })}</p>
          <p>{t("sessions.takeover.durationStatus", { minutes: request.durationMinutes })}</p>
          {request.status === "approved" ? <Button type="button" variant="primary" disabled={busy} onClick={() => void start()}>{t("sessions.takeover.start")}</Button> : null}
          {request.status === "active" && !attach ? <p data-slot="hint" className={hintClass}>{t("sessions.takeover.activeWithoutChannel")}</p> : null}
          {request.status === "active" ? <Button type="button" variant="danger" disabled={busy} onClick={() => void restore()}>{t("sessions.takeover.restore")}</Button> : null}
        </div>
      ) : null}
      {attach ? <div className="takeover-live" aria-label={t("sessions.takeover.live")}>
        <p role="status">{t("sessions.takeover.live")}</p>
        <ScreenViewer attach={attach.path} ticket={attach.ticket} onReconnect={() => void reconnect()} onClose={() => void restore()} onPhaseChange={onScreenPhase} />
      </div> : null}
      {notice ? <p role="status">{notice}</p> : null}
      {error ? <p role="alert">{error}</p> : null}
    </section>
  );
}
