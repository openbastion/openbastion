import { Account } from "../../shared/api";
import { useAppTranslation } from "../../shared/i18n";
import { AccountStatePill, EnvironmentCell } from "./AccountTable";
import { Badge, Button, dataTableClass, tableWrapClass, visuallyHiddenClass } from "@openbastion/ui";
import { GatedButton } from "../../shared/ui/GatedButton";

// The same accounts, read as access points: which target, over which protocol, under which
// access rule, and whether that access point can actually open a session. The operator can start
// a request from this row or open the account view for its identity, rotation and administration.
export function ResourceTable({ accounts, onOpen, onRequest }: { accounts: Account[]; onOpen: (account: Account) => void; onRequest: (account: Account) => void }) {
  const { t } = useAppTranslation();
  return (
    <div className={`${tableWrapClass} reference-table-wrap`}>
      <table data-slot="data-table" className={`${dataTableClass} reference-table resource-table`}>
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
              <td><strong className="reference-identifier">{account.name || account.id}</strong></td>
              <td><code className="reference-address">{account.targetHost}</code></td>
              <td><Badge className="reference-pill" tone="neutral">{account.protocol.toUpperCase()}</Badge></td>
              <td><EnvironmentCell /></td>
              <td>
                {account.approvalRequired
                  ? <Badge className="reference-pill" tone="neutral">{t("accounts.table.approvalRequired")}</Badge>
                  : <span className="reference-cell-muted">{t("accounts.reference.directAccess")}</span>}
              </td>
              <td><AccountStatePill account={account} /></td>
              <td className="reference-open-cell">
                <div className="reference-row-actions">
                  <GatedButton capability="sessions.create" onClick={() => onRequest(account)}>{t("accounts.table.requestSession")}</GatedButton>
                  <Button variant="ghost" className="reference-link" onClick={() => onOpen(account)}>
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
