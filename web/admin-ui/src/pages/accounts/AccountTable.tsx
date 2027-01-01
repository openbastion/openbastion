import { Account, type KubernetesTarget } from "../../shared/api";
import { useCapabilities } from "../../shared/capabilities";
import { GatedButton } from "../../shared/ui/GatedButton";
import { useAppTranslation } from "../../shared/i18n";
import { targetPinned } from "../../shared/protocols";
import { Badge, Button, cn, dataTableClass, tableWrapClass, visuallyHiddenClass } from "@openbastion/ui";
import { referenceAccountTableClass, referenceAddressClass, referenceCellMutedClass, referenceCellNoteClass, referenceCellWarningClass, referenceIdentifierClass, referenceMockTableClass, referenceNotePillClass, referencePillClass, referenceRowActionsClass, referenceTableClass, referenceTableWrapClass } from "../../shared/ui/reference-classes";

// What a row can ask of its account. The screen owns the calls and the notices; the table only
// says which account each button names.
export interface AccountActions {
  pinKey: (account: Account) => void;
  pinTls: (account: Account) => void;
  toggleApproval: (account: Account) => void;
  // Who answers for the account (ADR-0127).
  owner: (account: Account) => void;
  // The screen profile of an RDP account (ADR-0132).
  screenProfile: (account: Account) => void;
  // Per-direction browser SFTP grants for an SSH account (ADR-0202).
  browserSFTPPolicy: (account: Account) => void;
  // Exact local-forwarding destinations for an SSH account (ADR-0204).
  sshTunnelPolicy: (account: Account) => void;
  databaseMode: (account: Account) => void;
  // One account of the database for each connection, and those it made (ADR-0240).
  databaseIdentity: (account: Account) => void;
  sessionAccounts: (account: Account) => void;
  // The cluster a Kubernetes account recognises, and whether it may enter a container that reaches its node (ADR-0238).
  kubernetesAuthority: (account: Account) => void;
  kubernetesNodeAccess: (account: Account) => void;
  commandPolicy: (account: Account) => void;
  // The realm and KDCs of an RDP account (ADR-0100).
  kerberos: (account: Account) => void;
  // The line the target of a certificate account must hold (ADR-0226).
  authorityLine: (account: Account) => void;
  // From a stored password to a certificate per session (ADR-0226).
  convert: (account: Account) => void;
  rotate: (account: Account) => void;
  disable: (account: Account) => void;
  requestSession: (account: Account) => void;
}

// The state of an access point, as the Vault's fields alone allow it: an account that cannot
// present a pinned identity opens no session (ADR-0039, ADR-0071), and a disabled account opens
// none either. Nothing here is inferred from usage.
export function accountState(account: Account): "disabled" | "unpinned" | "available" {
  if (account.disabledAt) return "disabled";
  return targetPinned(account) ? "available" : "unpinned";
}

export function AccountStatePill({ account }: { account: Account }) {
  const { t } = useAppTranslation();
  const state = accountState(account);
  return (
    <Badge
      className={referencePillClass}
      tone={state === "available" ? "info" : state === "unpinned" ? "warning" : "neutral"}
    >
      {t(`accounts.state.${state}`)}
    </Badge>
  );
}

export function AccountTable({ accounts, actions }: { accounts: Account[]; actions: AccountActions }) {
  const { can } = useCapabilities();
  const { t } = useAppTranslation();
  return (
    <div className={cn(tableWrapClass, referenceTableWrapClass)}>
      <table data-slot="data-table" className={cn(dataTableClass, referenceTableClass, referenceMockTableClass, referenceAccountTableClass)}>
        <caption className={visuallyHiddenClass}>{t("accounts.table.caption")}</caption>
        <thead>
          <tr>
            <th scope="col">{t("accounts.reference.columns.resource")}</th>
            <th scope="col">{t("accounts.reference.columns.address")}</th>
            <th scope="col">{t("accounts.reference.columns.protocol")}</th>
            <th scope="col">{t("accounts.reference.columns.environment")}</th>
            <th scope="col">{t("accounts.reference.columns.access")}</th>
            <th scope="col">{t("accounts.reference.columns.state")}</th>
            <th scope="col">{t("accounts.table.actions")}</th>
          </tr>
        </thead>
        <tbody>
          {accounts.map((a) => (
            <tr key={a.id}>
              <td>
                <strong className={referenceIdentifierClass}>{a.name || a.id}</strong>
                <span className={referenceCellNoteClass}><code>{a.id}</code></span>
                {a.owner ? <span className={referenceCellNoteClass}>{t("accounts.table.owner", { owner: a.owner })}</span> : null}
                {a.declaration ? <span className={referenceCellNoteClass}>{t("accounts.declarations.by", { namespace: a.declaration.namespace })}</span> : null}
                {a.declaration && a.declaration.state !== "current" ? (
                  <Badge className={cn(referencePillClass, referenceNotePillClass)} tone="warning" title={t("accounts.declarations.notFollowed")}>{t(`accounts.declarations.accountStates.${a.declaration.state}`)}</Badge>
                ) : null}
              </td>
              <td>
                <code className={referenceAddressClass}>{a.targetHost}</code>
                {a.site ? <span className={referenceCellNoteClass}>{t("sites.ofAccount", { site: a.site })}</span> : null}
                <span className={referenceCellNoteClass}><TargetIdentity account={a} /></span>
              </td>
              <td><Badge className={referencePillClass} tone="neutral">{a.protocol.toUpperCase()}</Badge></td>
              <td><EnvironmentCell /></td>
              <td>
                {a.approvalRequired
                  ? <Badge className={referencePillClass} tone="neutral">{t("accounts.table.approvalRequired")}</Badge>
                  : <span className={referenceCellMutedClass}>{t("accounts.reference.directAccess")}</span>}
                <span className={referenceCellNoteClass}>{a.username}</span>
                {a.databaseMode ? <span className={referenceCellNoteClass}>{a.databaseName} · {t(`accounts.databaseMode.name.${a.databaseMode}`)}</span> : null}
                {a.databaseIdentity === "per_session" ? <span className={referenceCellNoteClass}>{t("accounts.databaseIdentity.perSession", { profile: a.databaseProfile })}</span> : null}
                {a.kubernetes ? <PodShell target={a.kubernetes} /> : null}
              </td>
              <td>
                <AccountStatePill account={a} />
                <span className={referenceCellNoteClass}><Rotation account={a} /></span>
                {a.stuckSessionAccounts ? <Badge className={cn(referencePillClass, referenceNotePillClass)} tone="danger">{t("accounts.sessionAccounts.stuck", { count: a.stuckSessionAccounts })}</Badge> : null}
              </td>
              <td data-slot="table-actions">
                <div className={referenceRowActionsClass}>
                  <GatedButton capability="sessions.create" extraAllowed={can("sessions.createOnBehalf")} onClick={() => actions.requestSession(a)}>{t("accounts.table.requestSession")}</GatedButton>
                  {a.protocol === "ssh" ? (
                    <GatedButton capability="accounts.pin" onClick={() => actions.pinKey(a)}>
                      {a.hostKeyFingerprint ? t("accounts.table.changeHostKey") : t("accounts.table.pinHostKey")}
                    </GatedButton>
                  ) : a.kubernetes ? (
                    <GatedButton capability="accounts.pin" onClick={() => actions.kubernetesAuthority(a)}>{t("accounts.table.kubernetesAuthority")}</GatedButton>
                  ) : (
                    <GatedButton capability="accounts.pin" onClick={() => actions.pinTls(a)}>
                      {a.tlsCertificateSha256 ? t("accounts.table.changeCertificate") : t("accounts.table.pinCertificate")}
                    </GatedButton>
                  )}
                  <GatedButton capability="accounts.approval" onClick={() => actions.toggleApproval(a)}>
                    {a.approvalRequired ? t("accounts.table.noApproval") : t("accounts.table.requireApproval")}
                  </GatedButton>
                  <GatedButton capability="accounts.owner" onClick={() => actions.owner(a)}>
                    {a.owner ? t("accounts.table.changeOwner") : t("accounts.table.nameOwner")}
                  </GatedButton>
                  {a.protocol === "rdp" ? (
                    <GatedButton capability="accounts.screenProfile" onClick={() => actions.screenProfile(a)}>
                      {t("accounts.table.screenProfile")}
                    </GatedButton>
                  ) : null}
                  {a.protocol === "ssh" ? (
                    <GatedButton capability="accounts.browserSFTPPolicy" onClick={() => actions.browserSFTPPolicy(a)}>
                      {t("accounts.table.browserSFTPPolicy")}
                    </GatedButton>
                  ) : null}
                  {a.protocol === "ssh" ? (
                    <GatedButton capability="accounts.sshTunnelPolicy" onClick={() => actions.sshTunnelPolicy(a)}>
                      {t("accounts.table.sshTunnelPolicy")}
                    </GatedButton>
                  ) : null}
                  {a.protocol === "ssh" || a.protocol === "kubernetes" ? (
                    <GatedButton capability="accounts.commandPolicy" onClick={() => actions.commandPolicy(a)}>
                      {t("accounts.table.commandPolicy")}
                    </GatedButton>
                  ) : null}
                  {a.protocol === "rdp" ? (
                    <GatedButton capability="accounts.kerberos" onClick={() => actions.kerberos(a)}>
                      {a.kerberos ? t("accounts.table.kerberosOn", { realm: a.kerberos.realm }) : t("accounts.table.kerberos")}
                    </GatedButton>
                  ) : null}
                  {a.databaseMode ? (
                    <GatedButton capability="accounts.databaseMode" onClick={() => actions.databaseMode(a)}>
                      {t(a.databaseMode === "read_write" ? "accounts.table.databaseReadOnly" : "accounts.table.databaseReadWrite")}
                    </GatedButton>
                  ) : null}
                  {a.protocol === "postgresql" ? (
                    <GatedButton capability="accounts.databaseIdentity" onClick={() => actions.databaseIdentity(a)}>
                      {t(a.databaseIdentity === "per_session" ? "accounts.table.databaseProfile" : "accounts.table.databaseIdentity")}
                    </GatedButton>
                  ) : null}
                  {a.databaseIdentity === "per_session" ? (
                    <GatedButton capability="accounts.databaseIdentity" onClick={() => actions.sessionAccounts(a)}>{t("accounts.table.sessionAccounts")}</GatedButton>
                  ) : null}
                  {a.kubernetes ? (
                    <GatedButton capability="accounts.kubernetesNodeAccess" onClick={() => actions.kubernetesNodeAccess(a)}>
                      {t(a.kubernetes.nodeAccessAllowed ? "accounts.table.kubernetesNodeRefuse" : "accounts.table.kubernetesNodeAllow")}
                    </GatedButton>
                  ) : null}
                  {a.sshAuthentication === "certificate" ? (
                    <Button type="button" onClick={() => actions.authorityLine(a)}>{t("accounts.table.authorityLine")}</Button>
                  ) : null}
                  {/* The Vault gives a line only when it could open this account with a certificate. */}
                  {a.sshAuthentication === "password" && a.sshAuthorityLine ? (
                    <GatedButton capability="accounts.sshAuthentication" onClick={() => actions.convert(a)}>
                      {t("accounts.table.convert")}
                    </GatedButton>
                  ) : null}
                  {a.protocol === "ssh" && a.sshAuthentication !== "certificate" ? (
                    <GatedButton capability="accounts.rotate" onClick={() => actions.rotate(a)}>
                      {t("accounts.table.rotate")}
                    </GatedButton>
                  ) : null}
                  <GatedButton capability="accounts.disable" variant="danger" onClick={() => actions.disable(a)}>
                    {t("accounts.table.disable")}
                  </GatedButton>
                </div>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

// The one container a shell opens in, what it runs, and whose rights whoever is in it has.
function PodShell({ target }: { target: KubernetesTarget }) {
  const { t } = useAppTranslation();
  return (
    <>
      <span className={referenceCellNoteClass}><code>{target.pod ? `${target.namespace}/${target.pod}` : target.namespace}</code> · {target.container}</span>
      {target.podSelector ? <span className={referenceCellNoteClass}>{t("accounts.kubernetes.selector", { selector: target.podSelector })}</span> : null}
      {target.podSelector ? <span className={referenceCellNoteClass}>{t("accounts.kubernetes.namespaceRights")}</span> : null}
      <span className={referenceCellNoteClass}><code>{target.command.join(" ")}</code></span>
      <span className={referenceCellNoteClass}>{t("accounts.kubernetes.podRights")}</span>
      {target.nodeAccessAllowed ? <Badge className={cn(referencePillClass, referenceNotePillClass)} tone="warning">{t("accounts.kubernetes.nodeAllowed")}</Badge> : null}
    </>
  );
}

// The environment of a target is not part of the account: the Vault stores the target's address,
// never a deployment stage. The reference column keeps its place and says so.
export function EnvironmentCell() {
  const { t } = useAppTranslation();
  return <span className={referenceCellMutedClass} title={t("accounts.reference.environmentUnavailable")}>—</span>;
}

// The pinned identity of the target: a host key for SSH (ADR-0039), a TLS certificate for a
// graphical target (ADR-0071). An account without one opens no session.
function TargetIdentity({ account: a }: { account: Account }) {
  const { t } = useAppTranslation();
  if (a.protocol === "ssh") {
    return a.hostKeyFingerprint
      ? <code title={a.hostKey}>{a.hostKeyFingerprint}</code>
      : <span className={referenceCellWarningClass}>{t("accounts.table.notPinned")}</span>;
  }
  if (a.kubernetes) return <code>{a.kubernetes.serverName}</code>;
  return a.tlsCertificateSha256
    ? <code title={a.targetDomain}>{a.tlsCertificateSha256}</code>
    : <span className={referenceCellWarningClass}>{t("accounts.table.notPinned")}</span>;
}

// The rotation a secret is under, and what the Vault reports about it: a cadence (ADR-0040), a
// rotation owed after a session (ADR-0044), one whose outcome is unknown (ADR-0127), and scheduled
// rotations that keep failing (ADR-0041).
function Rotation({ account: a }: { account: Account }) {
  const { t } = useAppTranslation();
  // No stored secret, so no rotation to report (ADR-0226).
  if (a.sshAuthentication === "certificate") return <span>{t("accounts.table.certificate")}</span>;
  return (
    <>
      <span>{a.rotationPolicy}</span>
      {a.rotationIntervalDays ? (
        <span> — {t("accounts.table.every", { days: a.rotationIntervalDays, next: a.nextRotationAt ?? "—" })}</span>
      ) : null}
      {a.rotationOwedSince ? (
        <Badge
          className={cn(referencePillClass, referenceNotePillClass)}
          tone="warning"
          title={t("accounts.table.rotationOwedTitle", { since: a.rotationOwedSince })}
        >
          {t("accounts.table.rotationOwed")}
        </Badge>
      ) : null}
      {a.rotationUnconfirmedSince ? (
        <Badge
          className={cn(referencePillClass, referenceNotePillClass)}
          tone="warning"
          title={t("accounts.table.rotationUnconfirmedTitle", { since: a.rotationUnconfirmedSince })}
        >
          {t("accounts.table.rotationUnconfirmed")}
        </Badge>
      ) : null}
      {a.rotationFailures ? (
        <Badge className={cn(referencePillClass, referenceNotePillClass)} tone="warning" title={t("accounts.table.rotationFailedTitle")}>
          {t("accounts.table.rotationFailed", { count: a.rotationFailures })}
        </Badge>
      ) : null}
    </>
  );
}
