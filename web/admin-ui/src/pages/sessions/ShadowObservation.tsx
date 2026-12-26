import { FormEvent, useEffect, useRef, useState } from "react";
import { sign } from "@openbastion/auth-ui";
import { Button, Form, FormField, Input, Select, Textarea, cn, hintClass, surfaceClass, panelClass } from "@openbastion/ui";
import { ApiError, SecretActionStepUpChallenge, Session, sessionPath, sessionHolder } from "../../shared/api";
import { useSignedIn } from "../../shared/session";
import { useAppTranslation } from "../../shared/i18n";
import { ShadowViewer } from "../screen/ShadowViewer";
import { shadowObservationClass, shadowObservationStepClass } from "./shadow-classes";

interface ShadowRequestView {
  id: string;
  sessionId: string;
  observerUserId: string;
  requesterUserId: string;
  protocol: "rdp" | "vnc";
  status: "pending_consent" | "notification_required" | "approved" | "rejected" | "active" | "ended" | "expired" | "revoked";
  consentMode: "explicit" | "notification_only";
  justification: string;
  ticketReference: string;
  durationMinutes: number;
}

interface ShadowAttach { ticket: string; expiresAt: string }
interface ActiveChallenge extends SecretActionStepUpChallenge { expiresAt: number }
type MFAProof = { factor: "totp"; totp_code: string } | { factor: "webauthn"; webauthn_response: Record<string, unknown> };

function hasWebAuthnOptions(value: unknown): boolean {
  if (!value || typeof value !== "object") return false;
  const publicKey = (value as { publicKey?: unknown }).publicKey;
  return Boolean(publicKey && typeof publicKey === "object" && typeof (publicKey as { challenge?: unknown }).challenge === "string");
}

function validRequest(value: unknown, session: Session, observer: string): ShadowRequestView | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  const envelope = value as Record<string, unknown>;
  const raw = envelope.request ?? value;
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return null;
  const r = raw as Record<string, unknown>;
  const statuses = ["pending_consent", "notification_required", "approved", "rejected", "active", "ended", "expired", "revoked"];
  if (typeof r.id !== "string" || !/^shd_[a-f0-9]{32}$/.test(r.id) || r.sessionId !== session.id ||
      r.observerUserId !== observer || r.requesterUserId !== sessionHolder(session) ||
      r.protocol !== session.protocol || (r.protocol !== "rdp" && r.protocol !== "vnc") ||
      (r.consentMode !== "explicit" && r.consentMode !== "notification_only") ||
      typeof r.status !== "string" || !statuses.includes(r.status) ||
      typeof r.justification !== "string" || typeof r.ticketReference !== "string" ||
      typeof r.durationMinutes !== "number" || !Number.isInteger(r.durationMinutes) || r.durationMinutes < 1 || r.durationMinutes > 60) return null;
  if (r.consentMode === "explicit" && r.status === "notification_required") return null;
  if (r.consentMode === "notification_only" && (r.status === "pending_consent" || r.status === "rejected")) return null;
  return r as unknown as ShadowRequestView;
}

function errorText(error: unknown): string {
  return error instanceof ApiError ? `${error.status} — ${error.message}` : String((error as Error)?.message ?? error);
}

// The observer is a distinct actor. The Broker remains authoritative for permission, MFA, consent,
// policy and budget; this component never receives a target credential or proxy capability.
export function ShadowObservation({ session }: { session: Session }) {
  const { t } = useAppTranslation();
  const { api, who } = useSignedIn();
  const [challenge, setChallenge] = useState<ActiveChallenge>();
  const [code, setCode] = useState("");
  const [justification, setJustification] = useState("");
  const [ticketReference, setTicketReference] = useState("");
  const [durationMinutes, setDurationMinutes] = useState(30);
  const [request, setRequest] = useState<ShadowRequestView | null>(null);
  const [available, setAvailable] = useState(false);
  const [viewer, setViewer] = useState<ShadowAttach | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const [notice, setNotice] = useState<string>();
  const inFlight = useRef(false);

  useEffect(() => {
    if (session.status !== "active" || (session.protocol !== "rdp" && session.protocol !== "vnc") || !who?.sub || who.sub === sessionHolder(session)) return;
    let disposed = false;
    setAvailable(false);
    void Promise.all([
      api.request<unknown>("GET", `${sessionPath(session.id)}/shadow-availability`),
      api.request<unknown>("GET", `${sessionPath(session.id)}/shadow-requests`),
    ]).then(([availability, raw]) => {
      if (disposed) return;
      const canRequest = Boolean(availability && typeof availability === "object" && !Array.isArray(availability) && (availability as Record<string, unknown>).available === true);
      setAvailable(canRequest);
      const current = validRequest(raw, session, who.sub);
      setRequest(current);
    }).catch((err) => {
      if (!disposed) { setAvailable(false); if (!(err instanceof ApiError && err.status === 404)) setError(errorText(err)); }
    });
    return () => { disposed = true; };
  }, [api, session.id, session.protocol, session.requestedBy, session.onBehalfOf, session.status, who?.sub]);

  if (session.status !== "active" || (session.protocol !== "rdp" && session.protocol !== "vnc") || !who?.sub || who.sub === sessionHolder(session)) return null;

  async function begin() {
    if (inFlight.current) return;
    inFlight.current = true; setBusy(true); setError(undefined); setNotice(undefined);
    try {
      const result = await api.request<SecretActionStepUpChallenge>("POST", `${sessionPath(session.id)}/shadow-step-up`);
      if (!result || typeof result.challenge !== "string" || result.challenge.length === 0 || result.challenge.length > 4096 ||
          result.expires_in !== 120 || !Array.isArray(result.factors) || result.factors.length === 0 || result.factors.length > 2 ||
          !result.factors.every((factor) => factor === "totp" || factor === "webauthn") || new Set(result.factors).size !== result.factors.length) {
        throw new Error(t("sessions.shadow.invalidChallenge"));
      }
      const factors = result.factors.filter((factor) => factor === "totp" || (factor === "webauthn" && hasWebAuthnOptions(result.webauthn)));
      if (factors.length === 0) throw new Error(t("sessions.shadow.noUsableFactor"));
      setChallenge({ ...result, factors, expiresAt: Date.now() + result.expires_in * 1000 });
      setCode("");
    } catch (err) { setError(errorText(err)); }
    finally { inFlight.current = false; setBusy(false); }
  }

  function cancelChallenge() { setChallenge(undefined); setCode(""); setError(undefined); }

  async function refreshRequest() {
    if (!who?.sub) return;
    setBusy(true); setError(undefined);
    try {
      const raw = await api.request<unknown>("GET", `${sessionPath(session.id)}/shadow-requests`);
      const current = validRequest(raw, session, who.sub);
      if (!current) throw new Error(t("sessions.shadow.invalidRequest"));
      setRequest(current);
      const availability = await api.request<unknown>("GET", `${sessionPath(session.id)}/shadow-availability`);
      setAvailable(Boolean(availability && typeof availability === "object" && !Array.isArray(availability) && (availability as Record<string, unknown>).available === true));
    } catch (err) { setAvailable(false); setError(errorText(err)); }
    finally { setBusy(false); }
  }

  async function submitProof(proof: MFAProof) {
    if (!challenge || !who?.sub) return;
    if (Date.now() >= challenge.expiresAt) { cancelChallenge(); setError(t("sessions.shadow.challengeExpired")); return; }
    setBusy(true); setError(undefined); setNotice(undefined);
    try {
      await api.request<unknown>("POST", `${sessionPath(session.id)}/shadow-requests`, {
        justification, ticketReference, durationMinutes, mfaProof: { challenge: challenge.challenge, ...proof },
      });
      setChallenge(undefined); setCode(""); setNotice(t("sessions.shadow.requestSubmitted"));
      await refreshRequest();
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
    inFlight.current = true; setBusy(true); setError(undefined);
    try {
      const assertion = await sign(challenge.webauthn, undefined);
      await submitProof({ factor: "webauthn", webauthn_response: assertion });
    } catch (err) { setError(errorText(err)); }
    finally { inFlight.current = false; setBusy(false); }
  }

  async function attachObserver() {
    if (!request || request.status !== "approved" || busy) return;
    setBusy(true); setError(undefined);
    try {
      const result = await api.request<ShadowAttach>("POST", `${sessionPath(session.id)}/shadow-attach-ticket`, undefined, "same-origin");
      if (!result || typeof result.ticket !== "string" || result.ticket.length < 32 || result.ticket.length > 256 ||
          typeof result.expiresAt !== "string" || Number.isNaN(Date.parse(result.expiresAt))) throw new Error(t("sessions.shadow.invalidAttach"));
      setViewer(result);
      await refreshRequest();
    } catch (err) { setError(errorText(err)); }
    finally { setBusy(false); }
  }

  function stopObserver() {
    // Unmounting the viewer closes its WebSocket. The RDP/VNC Proxy then reports the end over
    // its private mTLS callback; the browser is not allowed to assert a terminal state itself.
    setViewer(null);
    setNotice(t("sessions.shadow.stopRequested"));
  }

  const pending = request?.status === "pending_consent" || request?.status === "notification_required";
  const terminal = request && ["rejected", "ended", "expired", "revoked"].includes(request.status);
  const requestStatusText = request?.status === "pending_consent" ? t("sessions.shadow.pending")
    : request?.status === "notification_required" ? t("sessions.shadow.notification")
    : request?.status === "approved" ? t("sessions.shadow.approved")
    : request?.status === "rejected" ? t("sessions.shadow.rejected")
    : request?.status === "active" ? t("sessions.shadow.active")
    : request ? t("sessions.shadow.ended") : "";
  return (
    <section className={cn(surfaceClass, panelClass, shadowObservationClass)} aria-labelledby={`shadow-observation-${session.id}`}>
      <h3 id={`shadow-observation-${session.id}`}>{t("sessions.shadow.title")}</h3>
      <p data-slot="hint" className={hintClass}>{t("sessions.shadow.description")}</p>
      {available && !challenge && !request ? <Button type="button" variant="secondary" disabled={busy} onClick={() => void begin()}>{t("sessions.shadow.request")}</Button> : null}
      {challenge ? (
        <div className={shadowObservationStepClass} aria-busy={busy}>
          <p data-slot="hint" className={hintClass}>{t("sessions.shadow.stepUpExpires", { seconds: challenge.expires_in })}</p>
            <FormField id={`shadow-justification-${session.id}`} label={t("sessions.shadow.justification")} required>
              <Textarea value={justification} maxLength={1024} onChange={(event) => setJustification(event.target.value)} required />
            </FormField>
            <FormField id={`shadow-ticket-${session.id}`} label={t("sessions.shadow.ticketReference")} required>
              <Input value={ticketReference} maxLength={128} onChange={(event) => setTicketReference(event.target.value)} required pattern="[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}" />
            </FormField>
            <FormField id={`shadow-duration-${session.id}`} label={t("sessions.shadow.duration")}>
              <Select value={String(durationMinutes)} onChange={(event) => setDurationMinutes(Number(event.target.value))}>
                {[5, 10, 15, 30, 45, 60].map((minutes) => <option key={minutes} value={minutes}>{minutes} min</option>)}
              </Select>
            </FormField>
            <p data-slot="hint" className={hintClass}>{t("sessions.shadow.mfaHint")}</p>
            {challenge.factors.includes("totp") ? (
              <Form onSubmit={submitTOTP} aria-label={t("sessions.shadow.totpForm")}>
                <FormField id={`shadow-totp-${session.id}`} label={t("secondFactor.codeLabel")} required>
                  <Input inputMode="numeric" autoComplete="one-time-code" pattern="[0-9]{6,8}" maxLength={8} value={code} disabled={busy} onChange={(event) => setCode(event.target.value.replace(/\D/g, "").slice(0, 8))} />
                </FormField>
                <Button type="submit" variant="primary" disabled={busy || justification.trim().length < 10 || !ticketReference.trim() || !/^\d{6,8}$/.test(code)}>{t("sessions.shadow.submitRequest")}</Button>
              </Form>
            ) : null}
            {challenge.factors.includes("webauthn") ? <Button type="button" variant="primary" disabled={busy || justification.trim().length < 10 || !ticketReference.trim()} onClick={() => void useSecurityKey()}>{t("secondFactor.useKey")}</Button> : null}
            <Button type="button" variant="ghost" disabled={busy} onClick={cancelChallenge}>{t("common.actions.cancel")}</Button>
        </div>
      ) : null}
      {request ? (
        <div className={shadowObservationStepClass} aria-live="polite">
          <p>{requestStatusText}</p>
          <p>{t("sessions.shadow.consentMode", { mode: request.consentMode === "explicit" ? t("sessions.shadow.explicit") : t("sessions.shadow.notificationOnly") })}</p>
          {pending || request.status === "active" ? <Button type="button" variant="secondary" disabled={busy} onClick={() => void refreshRequest()}>{t("sessions.shadow.refresh")}</Button> : null}
          {request.status === "approved" && !viewer ? <Button type="button" variant="primary" disabled={busy} onClick={() => void attachObserver()}>{t("sessions.shadow.attach")}</Button> : null}
          {terminal && available ? <Button type="button" variant="secondary" disabled={busy} onClick={() => { setRequest(null); setError(undefined); }}>{t("sessions.shadow.newRequest")}</Button> : null}
        </div>
      ) : null}
      {viewer ? <ShadowViewer sessionId={session.id} protocol={session.protocol as "rdp" | "vnc"} attach={`${sessionPath(session.id)}/shadow`} ticket={viewer.ticket} onStop={() => void stopObserver()} /> : null}
      {notice ? <p role="status">{notice}</p> : null}
      {error ? <p role="alert">{error}</p> : null}
    </section>
  );
}
