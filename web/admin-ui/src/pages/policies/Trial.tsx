import { Alert } from "@openbastion/ui";
import { useAppTranslation } from "../../shared/i18n";
import { OutcomeBadge, PolicyTable } from "./PolicyTable";
import type { Overlaps, Simulation } from "./policyData";

// What a trial says: of a policy that would be created ("try"), or withdrawn ("withdraw").
export function Trial({ result, asked, role, of }: { result: Simulation; asked?: { resource: string; action: string }; role: string; of: "try" | "withdraw" }) {
  const { t } = useAppTranslation();
  const { refusal, redundant, overlaps, questions } = result;
  const overlapping = (which: Overlaps, title: string) => which.total === 0 ? null : (
    <div className="grid gap-2 min-w-0">
      <p>{title}</p>
      <PolicyTable caption={title} rows={which.policies.map((policy) => ({ policy }))} />
      {which.total > which.policies.length ? <p>{t("policies.shown", { shown: which.policies.length, total: which.total })}</p> : null}
    </div>
  );
  return (
    <section className="grid gap-3 min-w-0" aria-label={t("policies.try.title")}>
      <h4 className="m-0">{t("policies.try.title")}</h4>
      {refusal ? <Alert tone="danger">{t(`policies.${of}.refusals.${refusal}`)}</Alert> : <p role="status">{t(`policies.${of}.accepted`)}</p>}
      {asked ? (
        <p>
          {t("policies.try.question", { role, ...asked })} {t("policies.try.before")} <OutcomeBadge outcome={questions[0].before.outcome} />{" "}
          {t("policies.try.after")} <OutcomeBadge outcome={questions[0].after.outcome} />
        </p>
      ) : <p>{t("policies.try.noQuestion")}</p>}
      {redundant ? <Alert tone="warning">{t(`policies.${of}.redundant`, { name: redundant.name })}</Alert> : null}
      {overlapping(overlaps.sameRole, t("policies.try.sameRole"))}
      {overlapping(overlaps.otherRoles, t("policies.try.otherRoles"))}
      {overlaps.sameRole.total + overlaps.otherRoles.total === 0 ? <p>{t("policies.try.noOverlap")}</p> : null}
    </section>
  );
}
