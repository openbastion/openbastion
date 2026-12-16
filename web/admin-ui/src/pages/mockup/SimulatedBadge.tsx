import { Badge } from "@openbastion/ui";
import { useAppTranslation } from "../../shared/i18n";
import { simulatedBadgeClass } from "./mockup-classes";

// ADR-0164: every surface fed by simulatedData says so, visibly, next to its title.
export function SimulatedBadge() {
  const { t } = useAppTranslation();
  return <Badge tone="warning" className={simulatedBadgeClass} title={t("simulated.badgeTitle")}>{t("simulated.badge")}</Badge>;
}
