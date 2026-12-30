import { useEffect, useRef, useState } from "react";
import { Alert, AppConfirmDialog, Badge, Button, Label, Select, cn, dataTableClass, emptyStateClass, hintClass, surfaceClass, tableWrapClass, visuallyHiddenClass } from "@openbastion/ui";
import { TargetDeclaration, TargetDeclarations, declarationPath } from "../../shared/api";
import { Notice } from "../../shared/Notice";
import { useAppTranslation } from "../../shared/i18n";
import { useSignedIn } from "../../shared/session";
import { GatedButton } from "../../shared/ui/GatedButton";
import { Modal } from "../../shared/ui/Modal";
import { ReferencePager } from "../../shared/ui/ReferencePager";
import { referenceCellNoteClass, referenceIdentifierClass, referencePanelClass, referencePillClass, referenceTableClass, referenceTableToolbarClass, referenceTableWrapClass } from "../../shared/ui/reference-classes";
import { toolbarDateClass } from "../sessions/sessions-classes";
import { OnboardAccount } from "./OnboardAccount";

const filters = { waiting: "proposed,refused", adopted: "adopted", dismissed: "dismissed", withdrawn: "withdrawn", all: "" } as const;
type FilterName = keyof typeof filters;
const pageSize = 20;

const problems = ["spec", "protocol", "address", "address_refused", "username", "database", "pods", "no_cluster", "service", "service_closed", "description", "unreadable", "too_many", "bad_names"] as const;
type Problem = (typeof problems)[number] | "unknown";
const problemOf = (code: string): Problem => problems.find((p) => p === code) ?? "unknown";

const tones = { proposed: "warning", refused: "danger", adopted: "success", dismissed: "neutral", withdrawn: "neutral" } as const;

// The targets that teams declare in their Kubernetes namespaces (ADR-0242). None of it is an account:
// nothing opens until somebody who may create accounts adopts one, exactly as it reads here — the
// digest says so, and the Vault refuses it if it has changed since. Everything written by a team is
// shown under the name of its namespace, as text.
export function TargetDeclarationsPanel({ onAdopted }: { onAdopted: () => void }) {
  const { t, i18n } = useAppTranslation();
  const { api } = useSignedIn();
  const [filter, setFilter] = useState<FilterName>("waiting");
  const [page, setPage] = useState(1);
  const [data, setData] = useState<TargetDeclarations>();
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<unknown>();
  const [ok, setOk] = useState<string>();
  // Why a decision was refused: kept while the list is read again, which is what it asks for.
  const [refused, setRefused] = useState<unknown>();
  const [adopting, setAdopting] = useState<TargetDeclaration>();
  const [dismissing, setDismissing] = useState<TargetDeclaration>();
  const latest = useRef(0);

  function read() {
    const request = ++latest.current;
    setLoading(true);
    const query = new URLSearchParams({ page: String(page), pageSize: String(pageSize), ...(filters[filter] ? { status: filters[filter] } : {}) });
    api.request<TargetDeclarations>("GET", `/vault/target-declarations?${query.toString()}`)
      .then((result) => { if (request === latest.current) { setData(result); setError(undefined); } })
      .catch((err: unknown) => { if (request === latest.current) { setData(undefined); setError(err); } })
      .finally(() => { if (request === latest.current) setLoading(false); });
  }
  useEffect(() => {
    read();
    return () => { latest.current += 1; };
  }, [api, filter, page]);

  function decide(open: () => void) {
    setOk(undefined);
    setRefused(undefined);
    open();
  }

  async function dismiss(d: TargetDeclaration): Promise<boolean> {
    try {
      await api.request("POST", `${declarationPath(d)}/dismissal`, { digest: d.digest });
      setDismissing(undefined);
      setOk(t("accounts.declarations.dismissed", { declaration: `${d.namespace}/${d.name}` }));
      read();
      return true;
    } catch (err) {
      setDismissing(undefined);
      setRefused(err);
      read();
      return false;
    }
  }

  const watched = data?.namespaces ?? [];
  return (
    <section className={cn(surfaceClass, referencePanelClass)} aria-label={t("accounts.tabs.declarations")}>
      <div className={referenceTableToolbarClass}>
        <Label className={toolbarDateClass}>
          <span>{t("accounts.declarations.show")}</span>
          <Select value={filter} onChange={(event) => { setFilter(event.target.value as FilterName); setPage(1); }}>
            {(Object.keys(filters) as FilterName[]).map((name) => <option key={name} value={name}>{t(`accounts.declarations.filters.${name}`)}</option>)}
          </Select>
        </Label>
        <Button type="button" className="ms-auto" disabled={loading} onClick={() => decide(read)}>{t("accounts.declarations.refresh")}</Button>
      </div>
      <div className="[margin:0_var(--ob-reference-card-padding-x)_1rem] empty:hidden">
        <Notice error={refused ?? error} ok={ok} />
        {watched.filter((n) => n.problem).map((n) => (
          <Alert key={n.namespace} tone="warning">
            {t("accounts.declarations.namespaceProblem", { namespace: n.namespace, problem: t(`accounts.declarations.problems.${problemOf(n.problem ?? "")}`) })}{" "}
            {n.readAt ? t("accounts.declarations.staleSince", { date: new Date(n.readAt).toLocaleString(i18n.language) }) : t("accounts.declarations.neverRead")}
          </Alert>
        ))}
      </div>
      {loading && !data ? <p role="status" data-slot="empty-state" className={emptyStateClass}>{t("common.loading")}</p> : null}
      {data && watched.length === 0 ? <p data-slot="empty-state" className={emptyStateClass}>{t("accounts.declarations.off")}</p> : null}
      {data && watched.length > 0 && data.items.length === 0 ? <p data-slot="empty-state" className={emptyStateClass}>{t("accounts.declarations.empty")}</p> : null}
      {data && data.items.length > 0 ? (
        <div className={cn(tableWrapClass, referenceTableWrapClass)} aria-busy={loading}>
          <table data-slot="data-table" className={cn(dataTableClass, referenceTableClass)}>
            <caption className={visuallyHiddenClass}>{t("accounts.tabs.declarations")}</caption>
            <thead>
              <tr>
                <th scope="col">{t("accounts.declarations.columns.declaration")}</th>
                <th scope="col">{t("accounts.declarations.columns.target")}</th>
                <th scope="col">{t("accounts.declarations.columns.state")}</th>
                <th scope="col"><span className={visuallyHiddenClass}>{t("accounts.declarations.columns.actions")}</span></th>
              </tr>
            </thead>
            <tbody>
              {data.items.map((d) => (
                <tr key={`${d.namespace}/${d.name}`}>
                  <td>
                    <span className={referenceIdentifierClass}>{d.name}</span>
                    <span className={referenceCellNoteClass}>{t("accounts.declarations.by", { namespace: d.namespace })}</span>
                    {d.description ? <span className={referenceCellNoteClass}>{t("accounts.declarations.teamSays", { text: d.description })}</span> : null}
                  </td>
                  <td>{d.problem ? t(`accounts.declarations.problems.${problemOf(d.problem)}`) : <DeclaredTarget declaration={d} />}</td>
                  <td>
                    <Badge className={referencePillClass} tone={tones[d.status]}>{t(d.status === "proposed" && d.accountId ? "accounts.declarations.states.changed" : `accounts.declarations.states.${d.status}`)}</Badge>
                    {d.accountId ? <span className={referenceCellNoteClass}>{t("accounts.declarations.account", { id: d.accountId })}</span> : null}
                  </td>
                  <td>
                    {d.status === "proposed" || d.status === "dismissed" ? (
                      <GatedButton capability="accounts.onboard" aria-label={t("accounts.declarations.adoptOne", { declaration: `${d.namespace}/${d.name}` })} onClick={() => decide(() => setAdopting(d))}>{t("accounts.declarations.adopt")}</GatedButton>
                    ) : null}
                    {d.status === "proposed" ? (
                      <GatedButton capability="accounts.onboard" variant="ghost" aria-label={t("accounts.declarations.dismissOne", { declaration: `${d.namespace}/${d.name}` })} onClick={() => decide(() => setDismissing(d))}>{t("accounts.declarations.dismiss")}</GatedButton>
                    ) : null}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : null}
      {data && data.totalItems > 0 ? <ReferencePager page={data.page} pageSize={data.pageSize} totalItems={data.totalItems} noun={t("accounts.declarations.noun")} onPage={setPage} /> : null}
      <p data-slot="hint" className={cn(hintClass, "[padding:0_var(--ob-reference-card-padding-x)_1rem]")}>{t("accounts.declarations.hint")}</p>

      {adopting ? (
        <Modal open onOpenChange={(open) => { if (!open) { setAdopting(undefined); read(); } }} title={t("accounts.declarations.adoptOne", { declaration: `${adopting.namespace}/${adopting.name}` })} description={t("accounts.declarations.adoptDescription", { namespace: adopting.namespace })}>
          <DeclaredTarget declaration={adopting} />
          {adopting.accountId ? <Alert tone="warning">{t("accounts.declarations.otherAccount", { id: adopting.accountId })}</Alert> : null}
          <OnboardAccount
            declaration={adopting}
            onDone={(id, certificate) => {
              setAdopting(undefined);
              setOk(t(certificate ? "accounts.declarations.adoptedCertificate" : "accounts.declarations.adopted", { id }));
              read();
              onAdopted();
            }}
          />
        </Modal>
      ) : null}
      {dismissing ? (
        <AppConfirmDialog
          cancelLabel={t("common.actions.cancel")}
          workingLabel={t("common.actions.working")}
          title={t("accounts.declarations.dismissOne", { declaration: `${dismissing.namespace}/${dismissing.name}` })}
          description={t("accounts.declarations.dismissDescription")}
          confirmLabel={t("accounts.declarations.dismiss")}
          onCancel={() => setDismissing(undefined)}
          onConfirm={() => dismiss(dismissing)}
        />
      ) : null}
    </section>
  );
}

function DeclaredTarget({ declaration: d }: { declaration: TargetDeclaration }) {
  const { t } = useAppTranslation();
  const pods = d.kubernetes;
  return (
    <>
      <span className={referenceIdentifierClass}>{d.protocol} · {d.targetHost}</span>
      <span className={referenceCellNoteClass}>{t("accounts.declarations.username", { username: d.username })}</span>
      {d.databaseName ? <span className={referenceCellNoteClass}>{t("accounts.declarations.database", { name: d.databaseName })}</span> : null}
      {pods ? <span className={referenceCellNoteClass}>{t(pods.pod ? "accounts.declarations.pod" : "accounts.declarations.podsBy", { namespace: pods.namespace, pod: pods.pod || pods.podSelector, container: pods.container, command: pods.command.join(" ") })}</span> : null}
    </>
  );
}
