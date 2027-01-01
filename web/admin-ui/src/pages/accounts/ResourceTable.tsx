import { Account } from "../../shared/api";
import { useAppTranslation } from "../../shared/i18n";
import { AccountStatePill, EnvironmentCell } from "./AccountTable";
import { Badge, Button, cn, dataTableClass, tableWrapClass, visuallyHiddenClass } from "@openbastion/ui";
import { referenceAddressClass, referenceCellMutedClass, referenceCellNoteClass, referenceIdentifierClass, referenceLinkButtonClass, referenceOpenCellClass, referencePillClass, referenceRowActionsClass, referenceTableClass, referenceTableWrapClass } from "../../shared/ui/reference-classes";
import { useCapabilities } from "../../shared/capabilities";
import { GatedButton } from "../../shared/ui/GatedButton";

// The same accounts, read as access points: which target, over which protocol, under which
// access rule, and whether that access point can actually open a session. The operator can start
// a request from this row or open the account view for its identity, rotation and administration.
export function ResourceTable({ accounts, onOpen, onRequest }: { accounts: Account[]; onOpen: (account: Account) => void; onRequest: (account: Account) => void }) {
  const { can } = useCapabilities();
  const { t } = useAppTranslation();
  return (
    <div className={cn(tableWrapClass, referenceTableWrapClass)}>
      <table data-slot="data-table" className={cn(dataTableClass, referenceTableClass, "resource-table")}>
        <caption className={visuallyHiddenClass}>{t("accounts.reference.resourcesCaption")}</caption>
        <thead>
          <tr>
            <th scope="col">{t("accounts.reference.columns.resource")}</th>
            <th scope="col">{t("accounts.reference.columns.address")}</th>
            <th scope="col">{t("accounts.reference.columns.protocol")}</th>
            <th scope="col">{t("accounts.reference.columns.environment")}</th>
            <th scope="col">{t("accounts.reference.columns.access")}</th>
            <th scope="col">{t("accounts.reference.columns.state")}</th>
            <th scope="col"><span className={visuallyHiddenClass}>{t("accounts.table.actions")}</span></th>
          </tr>
        </thead>
        <tbody>
          {accounts.map((account) => (
            <tr key={account.id}>
              <td><strong className={referenceIdentifierClass}>{account.name || account.id}</strong></td>
              <td><code className={referenceAddressClass}>{account.targetHost}</code>{account.site ? <span className={referenceCellNoteClass}>{t("sites.ofAccount", { site: account.site })}</span> : null}</td>
              <td><Badge className={referencePillClass} tone="neutral">{account.protocol.toUpperCase()}</Badge></td>
              <td><EnvironmentCell /></td>
              <td>
                {account.approvalRequired
                  ? <Badge className={referencePillClass} tone="neutral">{t("accounts.table.approvalRequired")}</Badge>
                  : <span className={referenceCellMutedClass}>{t("accounts.reference.directAccess")}</span>}
              </td>
              <td><AccountStatePill account={account} /></td>
              <td className={referenceOpenCellClass}>
                <div className={referenceRowActionsClass}>
                  <GatedButton capability="sessions.create" extraAllowed={can("sessions.createOnBehalf")} onClick={() => onRequest(account)}>{t("accounts.table.requestSession")}</GatedButton>
                  <Button variant="ghost" className={referenceLinkButtonClass} onClick={() => onOpen(account)}>
                    {t("accounts.reference.open")} <span aria-hidden="true">↗</span>
                  </Button>
                </div>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
