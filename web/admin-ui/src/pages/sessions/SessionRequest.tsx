import { FormEvent, useEffect, useRef, useState } from "react";
import { Button, Checkbox, FormField, Input, Select, Textarea, hintClass } from "@openbastion/ui";
import { ApiError, Session, UsableAccount, UsableAccounts } from "../../shared/api";
import { useSignedIn } from "../../shared/session";
import { useAppTranslation } from "../../shared/i18n";
import { FormCard } from "../../shared/ui/FormCard";
import { useCapabilities } from "../../shared/capabilities";
import type { Account } from "../../shared/api";

const TICKET_MAX = 128;

type Field = "targetAccountId" | "justification" | "durationMinutes";

type LockedAccount = Pick<Account, "id" | "protocol">;

// A session request (POST /sessions), as docs/ui/reference-screens/openbastion-sessions-nouvelle-
// demande-*.svg draws it. The ticket is what an account that requires approval asks for
// (ADR-0067), in the format the platform declared; the Broker ignores it on any other account.
//
// One request per click: the lock is a ref, set before the first await, so two submits in the
// same tick cannot both pass it; the state only drives what the page shows. A missing field is
// said under it and nothing is sent; the Broker still checks everything (the protocol must be
// the account's, the ticket's format, the duration's bound). A request the server did not
// confirm keeps every field.
//
// The account is chosen from the caller's catalogue (GET /me/accounts, ADR-0161): the accounts its
// policies let it open a session on, and the protocol that goes with each. The catalogue only helps
// to choose — the Broker decides the request. When it cannot be read, is empty or truncated, the
// identifier can still be typed.
type Catalogue = { status: "loading" } | { status: "ready"; accounts: UsableAccount[]; truncated: boolean } | { status: "unavailable" };

function validCatalogue(v: unknown): v is UsableAccounts {
  if (!v || typeof v !== "object") return false;
  const c = v as Record<string, unknown>;
  return typeof c.truncated === "boolean" && Array.isArray(c.accounts) && c.accounts.every((a) => {
    const x = a as Record<string, unknown>;
    return !!x && typeof x.id === "string" && x.id !== "" && typeof x.name === "string" && typeof x.protocol === "string" && typeof x.approvalRequired === "boolean";
  });
}

export function SessionRequest({ onDone, onCancel, initialAccount }: { onDone: (s: Session) => void; onCancel?: () => void; initialAccount?: LockedAccount }) {
  const { t } = useAppTranslation();
  const { api } = useSignedIn();
  const { can } = useCapabilities();
  const mayBreakGlass = can("sessions.breakglass");
  const [f, setF] = useState({ targetAccountId: initialAccount?.id ?? "", protocol: initialAccount?.protocol ?? "ssh", justification: "", durationMinutes: "30", ticket: "", breakGlass: false });
  const [error, setError] = useState<unknown>();
  const [invalid, setInvalid] = useState<Partial<Record<Field, string>>>({});
  const [submitting, setSubmitting] = useState(false);
  const inFlight = useRef(false);
  const [catalogue, setCatalogue] = useState<Catalogue>({ status: "loading" });
  const [typing, setTyping] = useState(false);
  useEffect(() => {
    if (initialAccount) return;
    let current = true;
    api.request<unknown>("GET", "/me/accounts")
      .then((v) => { if (current) setCatalogue(validCatalogue(v) ? { status: "ready", accounts: v.accounts, truncated: v.truncated } : { status: "unavailable" }); })
      .catch(() => { if (current) setCatalogue({ status: "unavailable" }); });
    return () => { current = false; };
  }, [api, initialAccount]);
  const offered = catalogue.status === "ready" && catalogue.accounts.length > 0 && !typing ? catalogue.accounts : undefined;
  const chosen = offered?.find((a) => a.id === f.targetAccountId);
  const choose = (id: string) => {
    const account = offered?.find((a) => a.id === id);
    setF({ ...f, targetAccountId: id, protocol: account?.protocol ?? f.protocol });
    if ("targetAccountId" in invalid) setInvalid(({ targetAccountId: _gone, ...rest }) => rest);
  };
  const catalogueNote =
    catalogue.status === "unavailable" ? t("sessions.request.catalogueUnavailable")
      : catalogue.status === "ready" && catalogue.accounts.length === 0 ? t("sessions.request.catalogueEmpty")
        : catalogue.status === "ready" && catalogue.truncated ? t("sessions.request.catalogueTruncated")
          : undefined;
  const set = (k: keyof typeof f) => (e: { target: { value: string } }) => {
    setF({ ...f, [k]: e.target.value, ...(k === "protocol" && e.target.value.toLowerCase() !== "ssh" ? { breakGlass: false } : {}) });
    if (k in invalid) setInvalid(({ [k as Field]: _gone, ...rest }) => rest);
  };

  function validate(): Partial<Record<Field, string>> {
    const problems: Partial<Record<Field, string>> = {};
    if (!f.targetAccountId.trim()) problems.targetAccountId = t("sessions.request.errors.account");
    if (!f.justification.trim()) problems.justification = t("sessions.request.errors.justification");
    if (mayBreakGlass && f.breakGlass && f.protocol.toLowerCase() === "ssh" && f.justification.trim().length < 10) problems.justification = t("sessions.request.errors.breakGlassJustification");
    const minutes = Number(f.durationMinutes);
    if (!Number.isInteger(minutes) || minutes < 1 || minutes > 480) problems.durationMinutes = t("sessions.request.errors.duration");
    return problems;
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (inFlight.current) return;
    const problems = validate();
    setInvalid(problems);
    if (Object.keys(problems).length > 0) {
      setError(undefined);
      return;
    }
    inFlight.current = true;
    setSubmitting(true);
    setError(undefined);
    try {
      const { ticket, breakGlass: _breakGlass, ...rest } = f;
      const requestBreakGlass = mayBreakGlass && f.breakGlass && f.protocol.toLowerCase() === "ssh";
      // The protocol must be the account's: the Broker refuses any other, and routes on its own.
      // Break-Glass is a request flag, never a client-side grant: the Broker rechecks policy,
      // justification, duration and the independent approval requirement.
      const s = await api.request<Session>("POST", "/sessions", {
        ...rest,
        ...(ticket ? { ticket } : {}),
        ...(requestBreakGlass ? { breakGlass: true } : {}),
        durationMinutes: Number(f.durationMinutes),
      });
      setF({ ...f, justification: "", ticket: "", breakGlass: false });
      onDone(s);
    } catch (err) {
      const detail = err instanceof ApiError ? `${err.status} — ${err.message}` : String((err as Error)?.message ?? err);
      setError(new Error(`${t("sessions.request.errors.server")} (${detail})`));
    } finally {
      inFlight.current = false;
      setSubmitting(false);
    }
  }

  const hasProblems = Object.keys(invalid).length > 0;
  return (
    // Le formulaire vit dans une fenêtre qui porte déjà le titre « Demander une session » :
    // il ne le répète pas (maquette 07 de la proposition UI/UX).
    <FormCard
      label={t("sessions.request.label")}
      submitLabel={t("sessions.request.submit")}
      submittingLabel={t("sessions.request.submitting")}
      submitting={submitting}
      noValidate
      onSubmit={submit}
      error={error}
      footer={
        <>
          {hasProblems ? <p className="text-danger text-[0.8rem] leading-[1.4]" role="alert">{t("sessions.request.errors.summary")}</p> : null}
          <p data-slot="hint" className={hintClass}>{t("sessions.request.notApproval")}</p>
          <p data-slot="hint" className={hintClass}>{t("sessions.request.requiredNote")}</p>
        </>
      }
      secondaryAction={onCancel ? <Button type="button" onClick={onCancel}>{t("sessions.request.cancel")}</Button> : undefined}
    >
      <FormField
        id="session-request-account"
        label={t("sessions.request.account")}
        description={<>{offered ? t("sessions.request.catalogueHelp") : t("sessions.request.accountHelp")}{catalogueNote ? <> {catalogueNote}</> : null}</>}
        error={invalid.targetAccountId}
        required
      >
        {initialAccount ? (
          <Input value={`${initialAccount.id}`} readOnly disabled aria-label={t("sessions.request.account")} />
        ) : offered ? (
          <Select value={chosen ? f.targetAccountId : ""} onChange={(e) => choose(e.target.value)}>
            <option value="">{t("sessions.request.accountChoice")}</option>
            {offered.map((a) => (
              <option key={a.id} value={a.id}>
                {a.name} ({a.id}) — {a.protocol.toUpperCase()}{a.approvalRequired ? ` — ${t("sessions.request.approvalRequired")}` : ""}
              </option>
            ))}
          </Select>
        ) : (
          <Input value={f.targetAccountId} onChange={set("targetAccountId")} autoComplete="off" />
        )}
      </FormField>
      {!initialAccount && offered ? <Button type="button" variant="ghost" onClick={() => setTyping(true)}>{t("sessions.request.typeId")}</Button> : null}
      <FormField id="session-request-protocol" label={t("sessions.request.protocol")} description={t("sessions.request.protocolHelp")}>
        <Select value={f.protocol} onChange={set("protocol")} disabled={!!chosen || !!initialAccount}>
          <option value="ssh">SSH</option>
          <option value="vnc">VNC</option>
          <option value="rdp">RDP</option>
        </Select>
      </FormField>
      <FormField id="session-request-duration" label={t("sessions.request.duration")} description={t("sessions.request.durationHelp")} error={invalid.durationMinutes} required>
        <Input type="number" min={1} max={480} step={1} value={f.durationMinutes} onChange={set("durationMinutes")} />
      </FormField>
      {mayBreakGlass && f.protocol.toLowerCase() === "ssh" ? (
        <FormField id="session-request-break-glass" label={t("sessions.request.breakGlass")}>
          <div className="flex items-start gap-2">
            <Checkbox aria-label={t("sessions.request.breakGlass")} checked={f.breakGlass} onChange={(event) => setF({ ...f, breakGlass: event.target.checked })} />
            <span>{t("sessions.request.breakGlassHelp")}</span>
          </div>
        </FormField>
      ) : null}
      <FormField id="session-request-justification" label={t("sessions.columns.justification")} description={t("sessions.request.justificationHelp")} error={invalid.justification} required className="wide">
        <Textarea value={f.justification} onChange={set("justification")} rows={3} />
      </FormField>
      <FormField
        id="session-request-ticket"
        label={t("sessions.request.ticket")}
        description={<>{t("sessions.request.ticketHelp")} <span aria-live="polite">{t("sessions.request.ticketCount", { count: f.ticket.length, max: TICKET_MAX })}</span></>}
      >
        <Input value={f.ticket} onChange={set("ticket")} maxLength={TICKET_MAX} autoComplete="off" />
      </FormField>
    </FormCard>
  );
}
