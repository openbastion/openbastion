import { FormEvent, RefObject, useEffect, useRef, useState } from "react";
import { Alert, Button, Checkbox, Form, FormField, Input, Label, Sheet, SheetContent, SheetDescription, SheetTitle, formActionsClass, hintClass } from "@openbastion/ui";
import { sign, WebAuthnError, type Credentials } from "@openbastion/auth-ui";
import { ApiError } from "../../shared/api";
import { useCapabilities, type Capability } from "../../shared/capabilities";
import { useAppTranslation } from "../../shared/i18n";
import { useSignedIn } from "../../shared/session";
import { GatedButton } from "../../shared/ui/GatedButton";
import { maxReasonBytes, minReasonCharacters, validReason } from "../sessions/BulkTermination";
import { accountDialogFormClass } from "./account-dialog-classes";
import { UserSource, UserStateBadge } from "./UserLabels";
import { readActivation, readProofChallenge, readRoles, refusalText, uncertain, validRole, validUser, type Activation, type Gesture, type ProofChallenge, type UserAccount } from "./userAccounts";

export type PanelTarget = { userId: string } | { gesture: "create" };

const usersPath = "/directory/users";
const userPath = (id: string) => `${usersPath}/${encodeURIComponent(id)}`;

// One account and the changes an administrator makes to it (ADR-0229), or the creation of one. A
// change is asked with the revision read here: if the account changed since, the server refuses, and
// the account is read again before anything else is offered.
export function UserPanel({ target, credentials, onClose }: { target: PanelTarget; credentials?: Credentials; onClose: (changed: boolean) => void }) {
  const { t } = useAppTranslation();
  const { api, who } = useSignedIn();
  const userId = "userId" in target ? target.userId : undefined;
  const [user, setUser] = useState<UserAccount>();
  const [gesture, setGesture] = useState<Gesture | undefined>(userId ? undefined : "create");
  const [given, setGiven] = useState<{ username: string; activation: Activation }>();
  const [error, setError] = useState<string>();
  const [ok, setOk] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [reads, setReads] = useState(0);
  const changed = useRef(false);

  useEffect(() => {
    if (!userId) return;
    let current = true;
    setUser(undefined);
    api.request<unknown>("GET", userPath(userId))
      .then((response) => {
        if (!current) return;
        if (!validUser(response) || response.id !== userId) throw new Error("not the account asked for");
        setUser(response);
      })
      .catch((err: unknown) => { if (current) setError((before) => before ?? refusalText(err, t)); });
    return () => { current = false; };
  }, [api, userId, reads]);

  function readAgain() {
    setGesture(undefined);
    setReads((n) => n + 1);
  }

  function done(result: { user?: UserAccount; activation?: Activation }) {
    changed.current = true;
    setError(undefined);
    if (result.activation) setGiven({ username: (result.user ?? user)!.username, activation: result.activation });
    else {
      setUser(result.user);
      setOk(t(`users.gestures.${gesture}.done`));
    }
    setGesture(undefined);
  }

  // stale: the account is not, or may not be, as it was read.
  function stale(message: string) {
    changed.current = true;
    setError(message);
    if (userId) readAgain();
  }

  // The code is shown once: only its own button puts it away.
  const locked = busy || given !== undefined;
  const title = given || !gesture ? user?.username ?? given?.username ?? t("users.title") : t(`users.gestures.${gesture}.title`);

  return (
    <Sheet open onOpenChange={(open) => { if (!open && !locked) onClose(changed.current); }}>
      <SheetContent side="right" className="w-[min(36rem,calc(100vw-1.5rem))] max-sm:w-full" aria-busy={busy}>
        <SheetTitle>{title}</SheetTitle>
        <SheetDescription>{given ? t("users.code.title") : gesture ? t(`users.gestures.${gesture}.description`, { username: user?.username ?? "" }) : t("users.detail.description")}</SheetDescription>
        {error ? <Alert tone="danger">{error}</Alert> : null}
        {ok ? <Alert tone="success" role="status">{ok}</Alert> : null}
        {given ? (
          <ActivationCode username={given.username} activation={given.activation} onDone={() => {
            setGiven(undefined);
            if (userId) readAgain(); else onClose(true);
          }} />
        ) : gesture ? (
          <GestureForm key={gesture} gesture={gesture} user={user} credentials={credentials} onBusy={setBusy} onDone={done} onStale={stale}
            onError={setError} onCancel={() => { setError(undefined); if (userId) setGesture(undefined); else onClose(changed.current); }} />
        ) : (
          <>
            {!user && !error ? <p role="status">{t("common.loading")}</p> : null}
            {user ? <UserDetail user={user} own={user.id === who?.sub} onGesture={(next) => { setError(undefined); setOk(undefined); setGesture(next); }} /> : null}
            <div className={formActionsClass}><Button onClick={() => onClose(changed.current)}>{t("common.actions.close")}</Button></div>
          </>
        )}
      </SheetContent>
    </Sheet>
  );
}

function UserDetail({ user, own, onGesture }: { user: UserAccount; own: boolean; onGesture: (gesture: Gesture) => void }) {
  const { t, i18n } = useAppTranslation();
  const { can } = useCapabilities();
  const local = user.identitySource === "local";
  // Who takes hold of an account holds its roles: the server asks for the right on each of them.
  const withRoles = (right: Capability): Capability => (can(right) && user.roles.length > 0 ? "users.assignRoles" : right);
  return (
    <>
      <dl className="grid grid-cols-[minmax(8rem,0.7fr)_minmax(0,1.3fr)] gap-x-4 gap-y-3 text-sm [&_dd]:[overflow-wrap:anywhere]">
        <dt>{t("users.detail.displayName")}</dt><dd>{user.displayName || "—"}</dd>
        <dt>{t("users.columns.state")}</dt><dd><UserStateBadge state={user.state} /></dd>
        {user.disabledAt ? <><dt>{t("users.detail.disabledAt")}</dt><dd><time dateTime={user.disabledAt}>{new Intl.DateTimeFormat(i18n.language, { dateStyle: "medium", timeStyle: "short" }).format(new Date(user.disabledAt))}</time></dd></> : null}
        <dt>{t("users.columns.source")}</dt><dd><UserSource user={user} /></dd>
        <dt>{t("users.columns.roles")}</dt><dd>{user.roles.length > 0 ? user.roles.join(", ") : t("users.noRole")}</dd>
        <dt>{t("users.detail.id")}</dt><dd><code>{user.id}</code></dd>
      </dl>
      {local ? null : <p data-slot="hint" className={hintClass}>{t("users.detail.federated")}</p>}
      {own ? <p data-slot="hint" className={hintClass}>{t("users.errors.own_account")}</p> : (
        <div role="group" aria-label={t("users.columns.actions")} className="flex flex-wrap gap-2">
          {local ? <GatedButton capability={can("users.update") ? "users.assignRoles" : "users.update"} onClick={() => onGesture("roles")}>{t("users.gestures.roles.title")}</GatedButton> : null}
          {local && user.state !== "disabled" ? <GatedButton capability={withRoles("users.reset")} onClick={() => onGesture("activation-code")}>{t("users.gestures.activation-code.title")}</GatedButton> : null}
          {user.state === "disabled"
            ? <GatedButton capability={withRoles("users.enable")} variant="primary" onClick={() => onGesture("enable")}>{t("users.gestures.enable.title")}</GatedButton>
            : <GatedButton capability="users.disable" variant="danger" onClick={() => onGesture("disable")}>{t("users.gestures.disable.title")}</GatedButton>}
        </div>
      )}
    </>
  );
}

// ActivationCode: the one time the code is seen. It is not copied, stored or logged by the page.
function ActivationCode({ username, activation, onDone }: { username: string; activation: Activation; onDone: () => void }) {
  const { t, i18n } = useAppTranslation();
  const button = useRef<HTMLButtonElement>(null);
  useEffect(() => { button.current?.focus(); }, []);
  const until = new Intl.DateTimeFormat(i18n.language, { dateStyle: "medium", timeStyle: "short" }).format(new Date(activation.expiresAt));
  return (
    <section className="grid gap-3" aria-label={t("users.code.title")}>
      <Alert tone="warning">{t("users.code.once")}</Alert>
      <p className="m-0"><code data-testid="activation-code" className="text-md [overflow-wrap:anywhere]">{activation.code}</code></p>
      <p className="m-0">{t("users.code.use", { username, until })}</p>
      <div className={formActionsClass}><Button ref={button} variant="primary" onClick={onDone}>{t("users.code.done")}</Button></div>
    </section>
  );
}

interface Asked { method: string; path: string; body: Record<string, unknown> }

// One change: what it needs, then, when the server asks for it (428), the administrator's second
// factor. The proof goes with the very request it was asked for, which cannot be edited meanwhile.
function GestureForm({ gesture, user, credentials, onBusy, onDone, onStale, onError, onCancel }: {
  gesture: Gesture;
  user?: UserAccount;
  credentials?: Credentials;
  onBusy: (busy: boolean) => void;
  onDone: (result: { user?: UserAccount; activation?: Activation }) => void;
  onStale: (message: string) => void;
  onError: (message?: string) => void;
  onCancel: () => void;
}) {
  const { t } = useAppTranslation();
  const { api } = useSignedIn();
  const [username, setUsername] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [kept, setKept] = useState<string[]>(user?.roles ?? []);
  const [typed, setTyped] = useState("");
  const [reason, setReason] = useState("");
  const [asked, setAsked] = useState<Asked & { challenge: ProofChallenge }>();
  const [working, setWorking] = useState(false);
  const inFlight = useRef(false);
  const form = useRef<HTMLFormElement>(null);

  // The first field of each step: the button that led to it is gone.
  useEffect(() => { form.current?.querySelector<HTMLElement>("input, button")?.focus(); }, [asked]);

  const before = user?.roles ?? [];
  const wanted = readRoles(typed);
  const wrongRole = wanted.find((role) => !validRole(role));
  const roles = [...new Set([...kept, ...wanted])];
  const given = roles.filter((role) => !before.includes(role));
  const taken = before.filter((role) => !roles.includes(role));
  const ready = validReason(reason) && !wrongRole &&
    (gesture !== "create" || (username.trim() !== "" && displayName.trim() !== "")) &&
    (gesture !== "roles" || given.length + taken.length > 0);

  async function send(request: Asked, proof?: Record<string, unknown>) {
    if (inFlight.current) return;
    inFlight.current = true;
    setWorking(true);
    onBusy(true);
    onError(undefined);
    try {
      const answer = await api.request<unknown>(request.method, request.path, proof ? { ...request.body, proof } : request.body);
      const activation = readActivation(answer);
      const account = gesture === "create" ? (answer as { user?: unknown } | undefined)?.user : answer;
      if (gesture === "activation-code" && activation) onDone({ activation });
      else if (gesture === "create" && activation && validUser(account)) onDone({ user: account, activation });
      else if (gesture !== "create" && gesture !== "activation-code" && validUser(account) && account.id === user?.id) onDone({ user: account });
      else throw new Error("not the answer to this change");
    } catch (err) {
      const challenge = err instanceof ApiError && err.status === 428 ? readProofChallenge(err.body, Date.now()) : undefined;
      if (challenge) {
        setAsked({ ...request, challenge });
        return;
      }
      setAsked(undefined);
      if (err instanceof ApiError && err.status === 428) onError(t("users.proof.noFactor"));
      else if (uncertain(err)) onStale(t(gesture === "create" ? "users.errors.createUncertain" : "users.errors.uncertain"));
      else if (err instanceof ApiError && ["account_changed", "no_such_account", "account_disabled"].includes(err.message)) onStale(refusalText(err, t));
      else onError(refusalText(err, t));
    } finally {
      inFlight.current = false;
      setWorking(false);
      onBusy(false);
    }
  }

  function submit(event: FormEvent) {
    event.preventDefault();
    if (!ready) return;
    const why = reason.trim();
    void send(gesture === "create"
      ? { method: "POST", path: usersPath, body: { username: username.trim(), displayName: displayName.trim(), roles, reason: why } }
      : { method: gesture === "roles" ? "PUT" : "POST", path: `${userPath(user!.id)}/${gesture}`, body: { revision: user!.revision, reason: why, ...(gesture === "roles" ? { roles } : {}) } });
  }

  if (asked) {
    return (
      <Proof formRef={form} challenge={asked.challenge} credentials={credentials} working={working} onCancel={() => { setAsked(undefined); onError(undefined); }}
        onError={onError} onProof={(proof) => {
          if (Date.now() >= asked.challenge.expiresAt) {
            setAsked(undefined);
            onError(t("users.proof.expired"));
          } else void send(asked, { challenge: asked.challenge.challenge, ...proof });
        }} />
    );
  }

  return (
    <Form ref={form} className={accountDialogFormClass} onSubmit={submit} aria-label={t(`users.gestures.${gesture}.title`)}>
      {gesture === "create" ? (
        <>
          <FormField id="user-username" label={t("users.create.username")} description={t("users.create.usernameHelp")} required>
            <Input value={username} maxLength={256} autoComplete="off" spellCheck={false} disabled={working} onChange={(event) => setUsername(event.target.value)} />
          </FormField>
          <FormField id="user-display-name" label={t("users.detail.displayName")} required>
            <Input value={displayName} maxLength={256} autoComplete="off" disabled={working} onChange={(event) => setDisplayName(event.target.value)} />
          </FormField>
        </>
      ) : null}
      {gesture === "roles" && before.length > 0 ? (
        <fieldset disabled={working}>
          <legend>{t("users.roles.current")}</legend>
          {before.map((role) => (
            <Label key={role} className="flex items-center gap-2">
              <Checkbox checked={kept.includes(role)} onChange={(event) => { const { checked } = event.target; setKept((now) => checked ? [...now, role] : now.filter((r) => r !== role)); }} />
              {role}
            </Label>
          ))}
        </fieldset>
      ) : null}
      {gesture === "roles" || gesture === "create" ? (
        <FormField id="user-roles" label={t(gesture === "create" ? "users.columns.roles" : "users.roles.add")} description={t("users.roles.help")}
          error={wrongRole ? t("users.roles.invalid", { role: wrongRole }) : undefined}>
          <Input value={typed} autoComplete="off" spellCheck={false} disabled={working} onChange={(event) => setTyped(event.target.value)} />
        </FormField>
      ) : null}
      {gesture === "roles" && given.length + taken.length > 0 ? (
        <Alert tone="info" role="status">
          {[given.length > 0 ? t("users.roles.given", { roles: given.join(", ") }) : "", taken.length > 0 ? t("users.roles.taken", { roles: taken.join(", ") }) : ""].filter(Boolean).join(" ")}
        </Alert>
      ) : null}
      <FormField id="user-reason" label={t("users.reason")} description={t("users.reasonHelp", { min: minReasonCharacters, max: maxReasonBytes })} required>
        <Input value={reason} autoComplete="off" disabled={working} onChange={(event) => setReason(event.target.value)} />
      </FormField>
      <div className={formActionsClass}>
        <Button disabled={working} onClick={onCancel}>{t("common.actions.cancel")}</Button>
        <Button type="submit" variant={gesture === "disable" ? "danger" : "primary"} disabled={working || !ready}>{working ? t("common.actions.working") : t(`users.gestures.${gesture}.confirm`)}</Button>
      </div>
    </Form>
  );
}

function Proof({ formRef, challenge, credentials, working, onProof, onError, onCancel }: {
  formRef: RefObject<HTMLFormElement | null>;
  challenge: ProofChallenge;
  credentials?: Credentials;
  working: boolean;
  onProof: (proof: { factor: "totp"; code: string } | { factor: "webauthn"; webauthn: unknown }) => void;
  onError: (message?: string) => void;
  onCancel: () => void;
}) {
  const { t } = useAppTranslation();
  const [code, setCode] = useState("");
  const [signing, setSigning] = useState(false);
  const busy = working || signing;
  const totp = challenge.factors.includes("totp");

  async function useKey() {
    setSigning(true);
    onError(undefined);
    try {
      onProof({ factor: "webauthn", webauthn: await sign(challenge.webauthn, credentials) });
    } catch (err) {
      onError(t(err instanceof WebAuthnError && err.reason === "no-options" ? "secondFactor.keyNoOptions" : "secondFactor.keyNoAnswer"));
    } finally {
      setSigning(false);
    }
  }

  return (
    <Form ref={formRef} aria-label={t("users.proof.title")} onSubmit={(event) => {
      event.preventDefault();
      const sent = code;
      setCode("");
      if (totp && /^\d{6}$/.test(sent)) onProof({ factor: "totp", code: sent });
    }}>
      <p className="m-0">{t("users.proof.why")}</p>
      {totp ? (
        <FormField id="user-proof-code" label={t("secondFactor.codeLabel")} required>
          <Input inputMode="numeric" autoComplete="one-time-code" maxLength={6} disabled={busy} value={code} onChange={(event) => setCode(event.target.value.replace(/\D/g, "").slice(0, 6))} />
        </FormField>
      ) : null}
      <div className={formActionsClass}>
        <Button disabled={busy} onClick={onCancel}>{t("common.actions.cancel")}</Button>
        {challenge.factors.includes("webauthn") ? <Button variant={totp ? "secondary" : "primary"} disabled={busy} onClick={() => void useKey()}>{t("secondFactor.useKey")}</Button> : null}
        {totp ? <Button type="submit" variant="primary" disabled={busy || code.length !== 6}>{busy ? t("common.actions.working") : t("secondFactor.validate")}</Button> : null}
      </div>
    </Form>
  );
}
