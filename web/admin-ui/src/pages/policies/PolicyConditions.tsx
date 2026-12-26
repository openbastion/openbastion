import type { ReactNode } from "react";
import { Checkbox, FormField, Input, cn, formFieldsClass, hintClass } from "@openbastion/ui";
import { useAppTranslation } from "../../shared/i18n";
import { weekdays, type Conditions, type ConditionsDraft, type SupposedDraft } from "./policyData";

// useConditionLines is what a policy asks for (ADR-0236), one line for each condition.
export function useConditionLines(): (conditions: Conditions | undefined) => string[] {
  const { t } = useAppTranslation();
  return (conditions) => {
    if (!conditions) return [];
    if ("unreadable" in conditions) return [t("policies.conditions.unreadable")];
    const { time, networks, secondFactor } = conditions;
    return [
      ...(time ? [t(time.to <= time.from ? "policies.conditions.overnight" : "policies.conditions.hours", { ...time, days: time.days.map((day) => t(`policies.conditions.days.${day}`)).join(", ") })] : []),
      ...(networks ? [t("policies.conditions.from", { networks: networks.join(", ") })] : []),
      ...(secondFactor ? [t("policies.conditions.secondFactor")] : []),
    ];
  };
}

const groupClass = cn("wide m-0 p-0 border-0", formFieldsClass);
const legendClass = "p-0 mb-2 text-sm font-semibold";
const wideHintClass = cn("wide", hintClass);
const checkClass = "wide flex items-start gap-2";

function Check({ label, checked, onChange }: { label: string; checked: boolean; onChange: (checked: boolean) => void }): ReactNode {
  return <label className={checkClass}><Checkbox checked={checked} onChange={(event) => onChange(event.target.checked)} /><span>{label}</span></label>;
}

// The conditions of the policy being written. All of those ticked must be met.
export function ConditionFields({ value, onChange }: { value: ConditionsDraft; onChange: (change: Partial<ConditionsDraft>) => void }) {
  const { t } = useAppTranslation();
  return (
    <fieldset className={groupClass}>
      <legend className={legendClass}>{t("policies.conditions.title")}</legend>
      <p data-slot="hint" className={wideHintClass}>{t("policies.conditions.help")}</p>
      <Check label={t("policies.conditions.askTime")} checked={value.time} onChange={(time) => onChange({ time })} />
      {value.time ? (
        <>
          <fieldset className={groupClass}>
            <legend className={legendClass}>{t("policies.conditions.daysLabel")}</legend>
            <div className="wide flex flex-wrap gap-x-4 gap-y-2">
              {weekdays.map((day) => (
                <Check key={day} label={t(`policies.conditions.days.${day}`)} checked={value.days.includes(day)}
                  onChange={(on) => onChange({ days: weekdays.filter((d) => (d === day ? on : value.days.includes(d))) })} />
              ))}
            </div>
          </fieldset>
          <FormField id="policy-from" label={t("policies.conditions.start")} required>
            <Input type="time" value={value.from} onChange={(event) => onChange({ from: event.target.value })} />
          </FormField>
          <FormField id="policy-to" label={t("policies.conditions.end")} description={t("policies.conditions.endHelp")} required>
            <Input type="time" value={value.to} onChange={(event) => onChange({ to: event.target.value })} />
          </FormField>
          <FormField id="policy-zone" label={t("policies.conditions.zone")} description={t("policies.conditions.zoneHelp")} required>
            <Input value={value.timeZone} autoComplete="off" spellCheck={false} onChange={(event) => onChange({ timeZone: event.target.value })} />
          </FormField>
        </>
      ) : null}
      <FormField id="policy-networks" label={t("policies.conditions.networks")} description={t("policies.conditions.networksHelp")}>
        <Input value={value.networks} autoComplete="off" spellCheck={false} onChange={(event) => onChange({ networks: event.target.value })} />
      </FormField>
      <Check label={t("policies.conditions.askSecondFactor")} checked={value.secondFactor} onChange={(secondFactor) => onChange({ secondFactor })} />
      {value.secondFactor ? <p data-slot="hint" className={wideHintClass}>{t("policies.conditions.secondFactorHelp")}</p> : null}
    </fieldset>
  );
}

// The request a question supposes: when, from where, after which sign-in. Left empty, it is now, from
// an unknown address, without a second factor.
export function SupposedFields({ id, value, onChange }: { id: string; value: SupposedDraft; onChange: (change: Partial<SupposedDraft>) => void }) {
  const { t } = useAppTranslation();
  return (
    <fieldset className={groupClass}>
      <legend className={legendClass}>{t("policies.supposed.title")}</legend>
      <p data-slot="hint" className={wideHintClass}>{t("policies.supposed.help")}</p>
      <FormField id={`${id}-at`} label={t("policies.supposed.at")}>
        <Input type="datetime-local" value={value.at} onChange={(event) => onChange({ at: event.target.value })} />
      </FormField>
      <FormField id={`${id}-address`} label={t("policies.supposed.address")}>
        <Input maxLength={45} value={value.sourceAddress} autoComplete="off" spellCheck={false} onChange={(event) => onChange({ sourceAddress: event.target.value })} />
      </FormField>
      <Check label={t("policies.supposed.secondFactor")} checked={value.secondFactor} onChange={(secondFactor) => onChange({ secondFactor })} />
    </fieldset>
  );
}
