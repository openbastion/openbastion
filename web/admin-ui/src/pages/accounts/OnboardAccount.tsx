import { FormEvent, useEffect, useState } from "react";
import { Checkbox, FormField, Input, Label, Select, Textarea, hintClass } from "@openbastion/ui";
import { ApiError, RemoteSite, TargetDeclaration, declarationPath } from "../../shared/api";
import { useSignedIn } from "../../shared/session";
import { FormCard } from "../../shared/ui/FormCard";
import { useAppTranslation } from "../../shared/i18n";
import { isDatabase, protocols } from "../../shared/protocols";

// What each engine calls a database, and what it asks of its account.
const databases: Record<string, { maxLength: number; pattern?: string; hint: "accounts.onboard.databaseHint" | "accounts.onboard.mysqlHint" | "accounts.onboard.redisHint" | "accounts.onboard.mongoHint" | "accounts.onboard.sqlserverHint" }> = {
  postgresql: { maxLength: 63, hint: "accounts.onboard.databaseHint" },
  mysql: { maxLength: 64, hint: "accounts.onboard.mysqlHint" },
  redis: { maxLength: 9, pattern: "0|[1-9][0-9]*", hint: "accounts.onboard.redisHint" },
  mongodb: { maxLength: 63, pattern: String.raw`[^\/\\. "$*<>:\|?]+`, hint: "accounts.onboard.mongoHint" },
  sqlserver: { maxLength: 128, hint: "accounts.onboard.sqlserverHint" },
};

// A shell and its arguments, one per line: an argument may hold a space, and nothing here is quoted.
export const commandWords = (text: string): string[] => text.split("\n").map((word) => word.replace(/\r$/, "")).filter((word) => word.trim() !== "");

// Onboarding one privileged account: the target, how its secret rotates, the identity its target
// must present, and the secret — typed once, sent once, never shown again (the API never returns
// it). A VNC or RDP account has no host key and no rotation; its TLS pin comes next, by its own
// route (ADR-0071). An SSH account may open with a certificate signed for each session instead
// (ADR-0226): it has no secret, so nothing to rotate either.
//
// With a declaration (ADR-0242), the target is what the declaration says: this form neither asks it nor
// sends it, and asks for the rest.
export function OnboardAccount({ onDone, declaration }: { onDone: (id: string, certificate: boolean) => void; declaration?: TargetDeclaration }) {
  const { t } = useAppTranslation();
  const { api } = useSignedIn();
  // An account adopted from an earlier version of the declaration keeps the plain identifier and name.
  const version = declaration?.accountId ? declaration.digest.slice(0, 8) : "";
  const [f, setF] = useState({
    id: declaration ? ["acc", declaration.namespace, declaration.name, version].filter(Boolean).join("_") : "",
    name: declaration ? [`${declaration.namespace}/${declaration.name}`, version].filter(Boolean).join(" ") : "",
    username: "",
    targetHost: "",
    site: "",
    protocol: declaration?.protocol ?? "ssh",
    rotationPolicy: "manual",
    initialSecret: "",
    reconciliationAccountId: "",
    hostKey: "",
    rotationIntervalDays: "30",
    sshAuthentication: "password",
    databaseName: "",
    owner: "",
    certificateAuthority: "",
    serverName: "",
    namespace: "",
    podBy: "name",
    pod: "",
    podSelector: "",
    container: "",
    command: "/bin/sh",
  });
  // The sites an account may name (ADR-0250). An installation without them (501) says nothing of it; sites
  // that cannot be read are said, since an account made now would be reached directly for good.
  const [sites, setSites] = useState<string[]>([]);
  const [sitesUnread, setSitesUnread] = useState(false);
  useEffect(() => {
    if (declaration) return; // the target of a declaration is in the cluster of this installation
    let current = true;
    api.request<{ items: RemoteSite[] }>("GET", "/sites")
      .then((result) => { if (current) { setSites(result.items.map((site) => site.name)); setSitesUnread(false); } })
      .catch((err: unknown) => { if (current) setSitesUnread(!(err instanceof ApiError && err.status === 501)); });
    return () => { current = false; };
  }, [api, declaration]);
  const [approvalRequired, setApprovalRequired] = useState(false);
  const [error, setError] = useState<unknown>();
  const set = (k: keyof typeof f) => (e: { target: { value: string } }) => setF({ ...f, [k]: e.target.value });
  const ssh = f.protocol === "ssh";
  const database = isDatabase(f.protocol) ? databases[f.protocol] : undefined;
  const kubernetes = f.protocol === "kubernetes";
  const certificate = ssh && f.sshAuthentication === "certificate";

  async function submit(e: FormEvent) {
    e.preventDefault();
    setError(undefined);
    try {
      // The API takes the secret as bytes (base64 in JSON); it is never sent anywhere else.
      const bytes = new TextEncoder().encode(f.initialSecret);
      let bin = "";
      bytes.forEach((b) => (bin += String.fromCharCode(b)));
      const named = { ...(f.owner.trim() ? { owner: f.owner.trim() } : {}), ...(!declaration && f.site ? { site: f.site } : {}) };
      if (declaration) {
        const { id, name, hostKey, rotationPolicy, reconciliationAccountId } = f;
        const rotation = certificate || !ssh ? { rotationPolicy: "manual" } : { rotationPolicy, reconciliationAccountId, ...(rotationPolicy === "scheduled" ? { rotationIntervalDays: Number(f.rotationIntervalDays) } : {}) };
        await api.request("POST", `${declarationPath(declaration)}/adoption`, {
          digest: declaration.digest, id, name, ...named, ...rotation, approvalRequired,
          ...(ssh ? { hostKey } : {}), ...(certificate ? { sshAuthentication: "certificate" } : { initialSecret: btoa(bin) }),
        });
        onDone(id, certificate);
        return;
      }
      if (certificate) {
        const { id, name, username, targetHost, protocol, hostKey } = f;
        await api.request("POST", "/vault/accounts", { id, name, username, targetHost, protocol, hostKey, ...named, rotationPolicy: "manual", sshAuthentication: "certificate", approvalRequired });
        setF({ ...f, id: "", name: "", hostKey: "" });
        onDone(id, true);
        return;
      }
      // Only a scheduled account takes an interval (ADR-0040): the Vault refuses one elsewhere.
      const { rotationIntervalDays, sshAuthentication: _, databaseName, certificateAuthority, serverName, namespace, podBy, pod, podSelector, container, command, owner: __, site: ___, ...rest } = f;
      const schedule = f.rotationPolicy === "scheduled" ? { rotationIntervalDays: Number(rotationIntervalDays) } : {};
      // A VNC or RDP account has no host key and no rotation; its TLS pin comes next, by its own route.
      const shape = ssh ? { ...rest, ...schedule } : { ...rest, rotationPolicy: "manual", reconciliationAccountId: "", hostKey: "", ...(database ? { databaseName } : {}), ...(kubernetes ? { kubernetes: { certificateAuthority, serverName, namespace, ...(podBy === "labels" ? { podSelector } : { pod }), container, command: commandWords(command) } } : {}) };
      await api.request("POST", "/vault/accounts", { ...shape, ...named, approvalRequired, initialSecret: btoa(bin) });
      setF({ ...f, id: "", name: "", initialSecret: "", hostKey: "" });
      onDone(f.id, false);
    } catch (err) {
      setError(err);
    }
  }

  return (
    <FormCard
      label={t(declaration ? "accounts.declarations.adopt" : "accounts.onboard.label")}
      title={declaration ? undefined : t("accounts.onboard.label")}
      submitLabel={t(declaration ? "accounts.declarations.adopt" : "accounts.onboard.submit")}
      onSubmit={submit}
      error={error}
    >
      <FormField id="onboard-id" label={t("accounts.onboard.id")} required>
        <Input value={f.id} onChange={set("id")} pattern={certificate ? "[A-Za-z0-9_\\-]{1,64}" : "[A-Za-z0-9_.\\-]+"} />
      </FormField>
      <FormField id="onboard-name" label={t("accounts.onboard.name")} required>
        <Input value={f.name} onChange={set("name")} />
      </FormField>
      <FormField id="onboard-owner" label={t("accounts.onboard.owner")} description={t("accounts.onboard.ownerHint")}>
        <Input value={f.owner} onChange={set("owner")} maxLength={128} autoComplete="off" />
      </FormField>
      {declaration ? null : <>
      <FormField id="onboard-target" label={t("accounts.onboard.target")} required>
        <Input value={f.targetHost} onChange={set("targetHost")} />
      </FormField>
      {sites.length > 0 ? (
        <FormField id="onboard-site" label={t("accounts.onboard.site")} description={t("accounts.onboard.siteHint")}>
          <Select value={f.site} onChange={set("site")}>
            <option value="">{t("accounts.onboard.siteNone")}</option>
            {sites.map((site) => <option key={site} value={site}>{site}</option>)}
          </Select>
        </FormField>
      ) : null}
      {sitesUnread ? <p data-slot="hint" className={`${hintClass} wide`}>{t("accounts.onboard.sitesUnread")}</p> : null}
      <FormField id="onboard-username" label={t(kubernetes ? "accounts.onboard.serviceAccount" : "accounts.onboard.username")} required>
        <Input value={f.username} onChange={set("username")} />
      </FormField>
      <FormField id="onboard-protocol" label={t("accounts.onboard.protocol")}>
        <Select value={f.protocol} onChange={set("protocol")}>
          {protocols.map((p) => <option key={p.value} value={p.value}>{p.label}</option>)}
        </Select>
      </FormField>
      </>}
      {database && !declaration ? (
        <>
          <FormField id="onboard-database" label={t("accounts.onboard.database")} required>
            <Input value={f.databaseName} onChange={set("databaseName")} maxLength={database.maxLength} pattern={database.pattern} autoComplete="off" spellCheck={false} />
          </FormField>
          <p data-slot="hint" className={`${hintClass} wide`}>{t(database.hint)}</p>
        </>
      ) : null}
      {kubernetes && !declaration ? (
        <>
          <FormField id="onboard-namespace" label={t("accounts.onboard.namespace")} required>
            <Input value={f.namespace} onChange={set("namespace")} maxLength={63} autoComplete="off" spellCheck={false} />
          </FormField>
          <FormField id="onboard-pod-by" label={t("accounts.onboard.podBy")}>
            <Select value={f.podBy} onChange={set("podBy")}>
              <option value="name">{t("accounts.onboard.podByName")}</option>
              <option value="labels">{t("accounts.onboard.podByLabels")}</option>
            </Select>
          </FormField>
          {f.podBy === "labels" ? (
            <>
              <FormField id="onboard-pod-selector" label={t("accounts.onboard.podSelector")} description={t("accounts.onboard.podSelectorHint")} required>
                <Input value={f.podSelector} onChange={set("podSelector")} autoComplete="off" spellCheck={false} />
              </FormField>
              <p data-slot="hint" className={`${hintClass} wide`}>{t("accounts.onboard.podSelectorWarning")}</p>
            </>
          ) : (
            <FormField id="onboard-pod" label={t("accounts.onboard.pod")} required>
              <Input value={f.pod} onChange={set("pod")} maxLength={253} autoComplete="off" spellCheck={false} />
            </FormField>
          )}
          <FormField id="onboard-container" label={t("accounts.onboard.container")} required>
            <Input value={f.container} onChange={set("container")} maxLength={63} autoComplete="off" spellCheck={false} />
          </FormField>
          <FormField id="onboard-command" label={t("accounts.onboard.command")} description={t("accounts.onboard.commandHint")} required>
            <Textarea value={f.command} onChange={set("command")} rows={2} spellCheck={false} />
          </FormField>
          <FormField id="onboard-server-name" label={t("accounts.onboard.serverName")} description={t("accounts.onboard.serverNameHint")} required>
            <Input value={f.serverName} onChange={set("serverName")} maxLength={253} autoComplete="off" spellCheck={false} />
          </FormField>
          <FormField id="onboard-authority" label={t("accounts.onboard.certificateAuthority")} required className="wide">
            <Textarea value={f.certificateAuthority} onChange={set("certificateAuthority")} rows={4} spellCheck={false} placeholder="-----BEGIN CERTIFICATE-----" />
          </FormField>
          <p data-slot="hint" className={`${hintClass} wide`}>{t("accounts.onboard.kubernetesHint")}</p>
        </>
      ) : null}
      {ssh ? (
        <FormField id="onboard-authentication" label={t("accounts.onboard.authentication")}>
          {/* A secret already typed goes away with its field: it would be kept, out of sight. */}
          <Select value={f.sshAuthentication} onChange={(e) => setF({ ...f, sshAuthentication: e.target.value, initialSecret: "" })}>
            <option value="password">{t("accounts.onboard.authenticationPassword")}</option>
            <option value="certificate">{t("accounts.onboard.authenticationCertificate")}</option>
          </Select>
        </FormField>
      ) : null}
      {certificate ? <p data-slot="hint" className={`${hintClass} wide`}>{t("accounts.onboard.certificateHint")}</p> : null}
      {ssh && !certificate ? (
        <FormField id="onboard-rotation" label={t("accounts.onboard.rotation")}>
          <Select value={f.rotationPolicy} onChange={set("rotationPolicy")}>
            <option value="manual">{t("accounts.onboard.rotationManual")}</option>
            <option value="post_use">{t("accounts.onboard.rotationPostUse")}</option>
            <option value="scheduled">{t("accounts.onboard.rotationScheduled")}</option>
          </Select>
        </FormField>
      ) : null}
      {ssh && !certificate && f.rotationPolicy === "scheduled" ? (
        <FormField id="onboard-interval" label={t("accounts.onboard.interval")} required>
          <Input type="number" min={1} max={365} value={f.rotationIntervalDays} onChange={set("rotationIntervalDays")} />
        </FormField>
      ) : null}
      {ssh && !certificate ? (
        <FormField id="onboard-reconciliation" label={t("accounts.onboard.reconciliation")}>
          <Input value={f.reconciliationAccountId} onChange={set("reconciliationAccountId")} />
        </FormField>
      ) : null}
      {ssh ? (
        <FormField id="onboard-host-key" label={t("accounts.onboard.hostKey")} required className="wide">
          <Textarea value={f.hostKey} onChange={set("hostKey")} rows={2} spellCheck={false} placeholder="ssh-ed25519 AAAA…" />
        </FormField>
      ) : kubernetes ? null : (
        <p data-slot="hint" className={`${hintClass} wide`}>{t("accounts.onboard.tlsHint")}</p>
      )}
      <Label className="check">
        <Checkbox checked={approvalRequired} onChange={(e) => setApprovalRequired(e.target.checked)} />
        {t("accounts.onboard.approval")}
      </Label>
      {certificate ? null : (
        <FormField id="onboard-secret" label={t(kubernetes ? "accounts.onboard.token" : "accounts.onboard.initialSecret")} required>
          <Input type="password" autoComplete="new-password" value={f.initialSecret} onChange={set("initialSecret")} />
        </FormField>
      )}
    </FormCard>
  );
}
