import { FormEvent, ReactNode, useEffect, useRef, useState } from "react";
import { Alert, AppConfirmDialog, Badge, Checkbox, FormField, Input, Label, Textarea, cn, dataTableClass, emptyStateClass, hintClass, surfaceClass, tableWrapClass, visuallyHiddenClass } from "@openbastion/ui";
import { ApiError, RemoteAgent, RemoteAgentEnrollment, RemoteSite } from "../../shared/api";
import { Notice } from "../../shared/Notice";
import { useAppTranslation } from "../../shared/i18n";
import { useSignedIn } from "../../shared/session";
import { Button } from "../../shared/ui/Button";
import { FormCard } from "../../shared/ui/FormCard";
import { GatedButton } from "../../shared/ui/GatedButton";
import { Modal } from "../../shared/ui/Modal";
import { ReferenceCard } from "../../shared/ui/ReferenceCard";
import { referenceCardInsetHeadAndFootClass, referenceCellNoteClass, referenceIdentifierClass, referencePanelClass, referencePillClass, referenceTableClass, referenceTableToolbarClass, referenceTableWrapClass } from "../../shared/ui/reference-classes";

export const namePattern = "[a-z0-9]([a-z0-9\\-]{0,61}[a-z0-9])?";
const agentTones = { connected: "success", disconnected: "danger", pending: "warning", revoked: "neutral" } as const;

const agentPath = (a: RemoteAgent, action: "enrollment" | "revocation") => `/sites/${encodeURIComponent(a.site)}/agents/${encodeURIComponent(a.name)}/${action}`;

// Whether the targets of a site can be reached now: one connected agent is enough.
export function siteState(site: RemoteSite): "reachable" | "unreachable" | "noAgent" {
  if (site.agents.some((a) => a.status === "connected")) return "reachable";
  return site.agents.some((a) => a.status === "disconnected") ? "unreachable" : "noAgent";
}

// The remote sites and the agents that reach their targets (ADR-0250). What an agent may reach is
// written in its site and never comes here. What an agent says of itself is shown as its own word.
export function SitesPanel() {
  const { t, i18n } = useAppTranslation();
  const { api } = useSignedIn();
  const [sites, setSites] = useState<RemoteSite[]>();
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<unknown>();
  const [ok, setOk] = useState<string>();
  const [refused, setRefused] = useState<unknown>();
  const [withRevoked, setWithRevoked] = useState(false);
  const [creating, setCreating] = useState(false);
  const [declaringIn, setDeclaringIn] = useState<string>();
  const [enrollment, setEnrollment] = useState<RemoteAgentEnrollment>();
  const [revoking, setRevoking] = useState<RemoteAgent>();
  const latest = useRef(0);

  function read() {
    const request = ++latest.current;
    setLoading(true);
    api.request<{ items: RemoteSite[] }>("GET", "/sites")
      .then((result) => { if (request === latest.current) { setSites(result.items); setError(undefined); } })
      .catch((err: unknown) => { if (request === latest.current) { setSites(undefined); setError(err); } })
      .finally(() => { if (request === latest.current) setLoading(false); });
  }
  useEffect(() => {
    read();
    return () => { latest.current += 1; };
  }, [api]);

  function start(action: () => void) {
    setOk(undefined);
    setRefused(undefined);
    action();
  }

  async function newToken(a: RemoteAgent) {
    try {
      setEnrollment(await api.request<RemoteAgentEnrollment>("POST", agentPath(a, "enrollment")));
    } catch (err) {
      setRefused(err);
      read();
    }
  }

  async function revoke(a: RemoteAgent): Promise<boolean> {
    try {
      await api.request("POST", agentPath(a, "revocation"));
      setOk(t("sites.revoked", { agent: `${a.site}/${a.name}` }));
      return true;
    } catch (err) {
      setRefused(err);
      return false;
    } finally {
      setRevoking(undefined);
      read();
    }
  }

  if (error instanceof ApiError && error.status === 501) {
    return <section className={cn(surfaceClass, referencePanelClass)} aria-label={t("infrastructure.tabs.sites")}><p data-slot="empty-state" className={emptyStateClass}>{t("sites.off")}</p></section>;
  }
  const date = (value: string) => new Date(value).toLocaleString(i18n.language);
  return (
    <div className="grid gap-4">
      <section className={cn(surfaceClass, referencePanelClass)} aria-label={t("infrastructure.tabs.sites")}>
        <div className={referenceTableToolbarClass}>
          <Label className="check">
            <Checkbox checked={withRevoked} onChange={(event) => setWithRevoked(event.target.checked)} />
            {t("sites.withRevoked")}
          </Label>
          <Button type="button" className="ms-auto" disabled={loading} onClick={() => start(read)}>{t("sites.refresh")}</Button>
          <GatedButton capability="sites.manage" variant="primary" onClick={() => start(() => setCreating(true))}>{t("sites.create")}</GatedButton>
        </div>
        <div className="[margin:0_var(--ob-reference-card-padding-x)_1rem] empty:hidden"><Notice error={refused ?? error} ok={ok} /></div>
        {loading && !sites ? <p role="status" data-slot="empty-state" className={emptyStateClass}>{t("common.loading")}</p> : null}
        {sites?.length === 0 ? <p data-slot="empty-state" className={emptyStateClass}>{t("sites.empty")}</p> : null}
        <p data-slot="hint" className={cn(hintClass, "[padding:0_var(--ob-reference-card-padding-x)_1rem]")}>{t("sites.hint")}</p>
      </section>

      {(sites ?? []).map((site) => {
        const state = siteState(site);
        const agents = site.agents.filter((a) => withRevoked || a.status !== "revoked");
        return (
          <ReferenceCard
            key={site.name}
            title={site.name}
            subtitle={site.description || undefined}
            className={referenceCardInsetHeadAndFootClass}
            badge={
              <span className="flex flex-wrap items-center gap-2">
                <Badge className={referencePillClass} tone={state === "reachable" ? "success" : state === "unreachable" ? "danger" : "neutral"}>
                  {state === "unreachable" && site.unreachableSince ? t("sites.states.unreachableSince", { date: date(site.unreachableSince) }) : t(`sites.states.${state}`)}
                </Badge>
                <GatedButton capability="sites.manage" aria-label={t("sites.addAgentTo", { site: site.name })} onClick={() => start(() => setDeclaringIn(site.name))}>{t("sites.addAgent")}</GatedButton>
              </span>
            }
          >
            {agents.length === 0 ? <p data-slot="empty-state" className={emptyStateClass}>{t("sites.noAgent")}</p> : (
              <div className={cn(tableWrapClass, referenceTableWrapClass)} aria-busy={loading}>
                <table data-slot="data-table" className={cn(dataTableClass, referenceTableClass)}>
                  <caption className={visuallyHiddenClass}>{t("sites.agentsOf", { site: site.name })}</caption>
                  <thead>
                    <tr>
                      <th scope="col">{t("sites.columns.agent")}</th>
                      <th scope="col">{t("sites.columns.state")}</th>
                      <th scope="col">{t("sites.columns.links")}</th>
                      <th scope="col">{t("sites.columns.version")}</th>
                      <th scope="col"><span className={visuallyHiddenClass}>{t("sites.columns.actions")}</span></th>
                    </tr>
                  </thead>
                  <tbody>
                    {agents.map((a) => <AgentRow key={a.id} agent={a} date={date} onToken={() => start(() => void newToken(a))} onRevoke={() => start(() => setRevoking(a))} />)}
                  </tbody>
                </table>
              </div>
            )}
          </ReferenceCard>
        );
      })}

      {creating ? (
        <Modal open onOpenChange={(open) => { if (!open) setCreating(false); }} title={t("sites.create")} description={t("sites.createDescription")}>
          <CreateSite onDone={(name) => { setCreating(false); setOk(t("sites.created", { site: name })); read(); }} />
        </Modal>
      ) : null}
      {declaringIn ? (
        <Modal open onOpenChange={(open) => { if (!open) setDeclaringIn(undefined); }} title={t("sites.addAgentTo", { site: declaringIn })} description={t("sites.addAgentDescription")}>
          <DeclareAgent site={declaringIn} onDone={(given) => { setDeclaringIn(undefined); setEnrollment(given); read(); }} />
        </Modal>
      ) : null}
      {enrollment ? (
        <Modal open onOpenChange={(open) => { if (!open) { setEnrollment(undefined); read(); } }} title={t("sites.enroll.title", { agent: `${enrollment.agent.site}/${enrollment.agent.name}` })} description={t("sites.enroll.description", { time: new Date(enrollment.enrollment.expiresAt).toLocaleTimeString(i18n.language) })}>
          <EnrollmentText enrollment={enrollment.enrollment}>
            <li>{t("sites.enroll.install")}</li>
            <li>{t("sites.enroll.run")} <code>openbastion-agent enroll</code></li>
            <li>{t("sites.enroll.paste")}</li>
            <li>{t("sites.enroll.allow")} <code>allowed-targets</code></li>
          </EnrollmentText>
        </Modal>
      ) : null}
      {revoking ? (
        <AppConfirmDialog
          cancelLabel={t("common.actions.cancel")}
          workingLabel={t("common.actions.working")}
          title={t("sites.revokeOne", { agent: `${revoking.site}/${revoking.name}` })}
          description={t("sites.revokeDescription")}
          confirmLabel={t("sites.revoke")}
          onCancel={() => setRevoking(undefined)}
          onConfirm={() => revoke(revoking)}
        />
      ) : null}
    </div>
  );
}

function AgentRow({ agent: a, date, onToken, onRevoke }: { agent: RemoteAgent; date: (value: string) => string; onToken: () => void; onRevoke: () => void }) {
  const { t } = useAppTranslation();
  const sum = (of: (p: RemoteAgent["presence"][number]) => number) => a.presence.reduce((total, p) => total + of(p), 0);
  const versions = [...new Set(a.presence.map((p) => [p.version, p.arch].filter(Boolean).join(" · ")))];
  const name = `${a.site}/${a.name}`;
  return (
    <tr>
      <td>
        <span className={referenceIdentifierClass}>{a.name}</span>
        {a.keySha256 ? <span className={referenceCellNoteClass} title={a.keySha256}>{t("sites.key", { key: a.keySha256.slice(0, 16) })}</span> : null}
      </td>
      <td>
        <Badge className={referencePillClass} tone={agentTones[a.status]}>{t(`sites.agentStates.${a.status}`)}</Badge>
        {a.revokedAt ? <span className={referenceCellNoteClass}>{t("sites.revokedBy", { who: a.revokedBy, date: date(a.revokedAt) })}</span>
          : a.enrolledAt ? <span className={referenceCellNoteClass}>{t("sites.enrolledAt", { date: date(a.enrolledAt) })}</span> : null}
      </td>
      <td>{a.presence.length > 0 ? t("sites.links", { tunnels: sum((p) => p.tunnels), waiting: sum((p) => p.waitingLinks), instances: a.presence.length }) : "—"}</td>
      <td>{versions.length > 0 ? <>{versions.join(", ")}<span className={referenceCellNoteClass}>{t("sites.saidByAgent")}</span></> : "—"}</td>
      <td>
        {a.status === "pending" ? <GatedButton capability="sites.manage" aria-label={t("sites.tokenFor", { agent: name })} onClick={onToken}>{t("sites.token")}</GatedButton> : null}
        {a.status !== "revoked" ? <GatedButton capability="sites.manage" variant="ghost" aria-label={t("sites.revokeOne", { agent: name })} onClick={onRevoke}>{t("sites.revoke")}</GatedButton> : null}
      </td>
    </tr>
  );
}

function CreateSite({ onDone }: { onDone: (name: string) => void }) {
  const { t } = useAppTranslation();
  const { api } = useSignedIn();
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const { sending, error, submit } = useSending(async () => {
    await api.request("POST", "/sites", { name, description });
    onDone(name);
  });
  return (
    <FormCard label={t("sites.create")} submitLabel={t("sites.create")} submitting={sending} onSubmit={submit} error={error}>
      <FormField id="site-name" label={t("sites.name")} description={t("sites.nameHint")} required>
        <Input value={name} onChange={(e) => setName(e.target.value)} pattern={namePattern} maxLength={63} autoComplete="off" spellCheck={false} />
      </FormField>
      <FormField id="site-description" label={t("sites.description")}>
        <Input value={description} onChange={(e) => setDescription(e.target.value)} maxLength={256} autoComplete="off" />
      </FormField>
    </FormCard>
  );
}

function DeclareAgent({ site, onDone }: { site: string; onDone: (given: RemoteAgentEnrollment) => void }) {
  const { t } = useAppTranslation();
  const { api } = useSignedIn();
  const [name, setName] = useState("");
  const { sending, error, submit } = useSending(async () => {
    onDone(await api.request<RemoteAgentEnrollment>("POST", `/sites/${encodeURIComponent(site)}/agents`, { name }));
  });
  return (
    <FormCard label={t("sites.addAgent")} submitLabel={t("sites.addAgent")} submitting={sending} onSubmit={submit} error={error}>
      <FormField id="agent-name" label={t("sites.agentName")} description={t("sites.nameHint")} required>
        <Input value={name} onChange={(e) => setName(e.target.value)} pattern={namePattern} maxLength={63} autoComplete="off" spellCheck={false} />
      </FormField>
    </FormCard>
  );
}

// One request at a time: declaring twice would make two agents, or show the token of neither.
export function useSending(send: () => Promise<void>) {
  const [sending, setSending] = useState(false);
  const [error, setError] = useState<unknown>();
  async function submit(e: FormEvent) {
    e.preventDefault();
    if (sending) return;
    setSending(true);
    setError(undefined);
    try {
      await send();
    } catch (err) {
      setError(err);
      setSending(false);
    }
  }
  return { sending, error, submit };
}

// In short lines: a terminal keeps only the start of a long one (1,024 characters on macOS).
export function pasted(value: RemoteAgentEnrollment["enrollment"]): string {
  const raw = Array.from(new TextEncoder().encode(JSON.stringify(value)), (byte) => String.fromCharCode(byte)).join("");
  return btoa(raw).replace(/(.{76})(?=.)/g, "$1\n");
}

// What the administrator gives to the agent, shown this once: it holds a token good for one enrolment.
// children are the steps, one li each.
export function EnrollmentText({ enrollment, children }: { enrollment: RemoteAgentEnrollment["enrollment"]; children: ReactNode }) {
  const { t } = useAppTranslation();
  const [copied, setCopied] = useState<boolean>();
  const text = pasted(enrollment);

  async function copy() {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(true);
    } catch {
      setCopied(false); // no clipboard here, or refused: the text can still be selected
    }
  }

  return (
    <>
      <ol className="grid gap-2 [padding-inline-start:1.25rem]">
        {children}
      </ol>
      <FormField id="enrollment" label={t("sites.enroll.text")}>
        <Textarea value={text} readOnly rows={6} spellCheck={false} onFocus={(e) => e.target.select()} />
      </FormField>
      <Button type="button" variant="primary" onClick={() => void copy()}>{t("sites.enroll.copy")}</Button>
      {copied === true ? <Alert tone="success">{t("sites.enroll.copied")}</Alert> : null}
      {copied === false ? <Alert tone="danger">{t("sites.enroll.copyFailed")}</Alert> : null}
      <p data-slot="hint" className={hintClass}>{t("sites.enroll.once")}</p>
    </>
  );
}
