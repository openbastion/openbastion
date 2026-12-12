import { ReactNode } from "react";
import { cn } from "@openbastion/ui";
import { useAppTranslation } from "../i18n";
import {
  referenceMetricClass, referenceMetricDetailAccentClass, referenceMetricDetailClass, referenceMetricLabelClass,
  referenceMetricValueClass, referenceMetricValueCompactClass, referenceMetricValueUnavailableClass,
} from "./reference-classes";

// The indicator card of the reference screens (Accès privilégiés, Audit & conformité): a label,
// one figure and one line saying what the figure covers. A figure the public API cannot produce
// is shown as an em dash with the reason, never as a plausible number.
export function ReferenceMetric({
  label,
  value,
  detail,
  loading = false,
  tone = "default",
  size = "default",
}: {
  label: string;
  value?: number | string;
  detail: ReactNode;
  loading?: boolean;
  tone?: "default" | "accent";
  size?: "default" | "compact";
}) {
  const { t } = useAppTranslation();
  const missing = !loading && (value === undefined || value === "");
  const valueClass = size === "compact" ? referenceMetricValueCompactClass : referenceMetricValueClass;
  return (
    <article data-slot="reference-metric" className={referenceMetricClass}>
      <p className={referenceMetricLabelClass}>{label}</p>
      {loading ? (
        <p className={valueClass} role="status">…</p>
      ) : (
        <p className={cn(valueClass, missing && referenceMetricValueUnavailableClass)}>{missing ? "—" : value}</p>
      )}
      <p className={cn(referenceMetricDetailClass, tone === "accent" && referenceMetricDetailAccentClass)} title={missing ? t("common.noApiContract") : undefined}>{detail}</p>
    </article>
  );
}
