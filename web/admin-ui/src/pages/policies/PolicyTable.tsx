import type { ReactNode } from "react";
import { Badge, cn, dataTableClass, tableWrapClass, visuallyHiddenClass } from "@openbastion/ui";
import { useAppTranslation } from "../../shared/i18n";
import { referenceCellNoteClass, referenceIdentifierClass, referencePillClass, referenceTableClass, referenceTableWrapClass } from "../../shared/ui/reference-classes";
import { useConditionLines } from "./PolicyConditions";
import type { Outcome, Part, Policy } from "./policyData";

export function EffectBadge({ effect }: { effect: string }) {
  const { t } = useAppTranslation();
  return <Badge className={referencePillClass} tone={effect === "deny" ? "warning" : "info"}>{t(`policies.form.${effect}`)}</Badge>;
}

export function OutcomeBadge({ outcome }: { outcome: Outcome }) {
  const { t } = useAppTranslation();
  return <Badge className={referencePillClass} tone={outcome === "allowed" ? "info" : "warning"}>{t(`policies.outcomes.${outcome}`)}</Badge>;
}

// Policies, and for an explanation what each does to the answer.
export function PolicyTable({ caption, rows, busy, gesture }: { caption: string; rows: { policy: Policy; part?: Part; unmet?: string[] }[]; busy?: boolean; gesture?: (policy: Policy) => ReactNode }): ReactNode {
  const { t, i18n } = useAppTranslation();
  const lines = useConditionLines();
  const explained = rows.some((row) => row.part);
  return (
    <div className={cn(tableWrapClass, referenceTableWrapClass)} aria-busy={busy}>
      <table data-slot="data-table" className={cn(dataTableClass, referenceTableClass)}>
        <caption className={visuallyHiddenClass}>{caption}</caption>
        <thead>
          <tr>
            {explained ? <th scope="col">{t("policies.columns.part")}</th> : null}
            <th scope="col">{t("policies.columns.name")}</th>
            <th scope="col">{t("policies.columns.role")}</th>
            <th scope="col">{t("policies.columns.resource")}</th>
            <th scope="col">{t("policies.columns.action")}</th>
            <th scope="col">{t("policies.columns.effect")}</th>
            {gesture ? <th scope="col">{t("policies.columns.gestures")}</th> : null}
          </tr>
        </thead>
        <tbody>
          {rows.map(({ policy, part, unmet }) => (
            <tr key={policy.id}>
              {part ? <td>{t(`policies.parts.${part}`)}{unmet ? <span className={referenceCellNoteClass}>{unmet.map((kind) => t(`conditions.kinds.${kind}`)).join(", ")}</span> : null}</td> : null}
              <td>
                <span className={referenceIdentifierClass}>{policy.name}</span>
                <span className={referenceCellNoteClass}>{t("policies.createdBy", { who: policy.createdBy || "—", when: new Date(policy.createdAt).toLocaleString(i18n.language) })}</span>
              </td>
              <td>{policy.role}</td>
              <td><code>{policy.resourcePattern}</code></td>
              <td><code>{policy.actionPattern}</code></td>
              <td><EffectBadge effect={policy.effect} />{lines(policy.conditions).map((line) => <span key={line} className={referenceCellNoteClass}>{line}</span>)}</td>
              {gesture ? <td>{gesture(policy)}</td> : null}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

// PolicyTerms is what one policy says, in the window that acts on it.
export function PolicyTerms({ policy }: { policy: Pick<Policy, "effect" | "role" | "resourcePattern" | "actionPattern" | "conditions"> }) {
  const { t } = useAppTranslation();
  const conditions = useConditionLines()(policy.conditions);
  return (
    <dl className="grid grid-cols-[minmax(6rem,0.4fr)_minmax(0,1.6fr)] gap-x-4 gap-y-2 m-0 text-sm [&_dd]:m-0 [&_dd]:[overflow-wrap:anywhere]">
      <dt>{t("policies.columns.effect")}</dt><dd><EffectBadge effect={policy.effect} /></dd>
      <dt>{t("policies.columns.role")}</dt><dd>{policy.role}</dd>
      <dt>{t("policies.columns.resource")}</dt><dd><code>{policy.resourcePattern}</code></dd>
      <dt>{t("policies.columns.action")}</dt><dd><code>{policy.actionPattern}</code></dd>
      {conditions.length > 0 ? <><dt>{t("policies.conditions.title")}</dt><dd>{conditions.map((line) => <div key={line}>{line}</div>)}</dd></> : null}
    </dl>
  );
}
