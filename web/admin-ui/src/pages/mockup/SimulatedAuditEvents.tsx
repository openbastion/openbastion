import { useAppTranslation } from "../../shared/i18n";
import { simulatedAuditEvents } from "./simulatedData";
import { SimulatedBadge } from "./SimulatedBadge";
import { simulatedEventClass, simulatedEventListClass, simulatedEventTopClass, simulatedPanelClass, simulatedPanelHeadingClass, simulatedPanelNoteClass } from "./mockup-classes";

// Structured audit events as the mockup shows them: event type, UTC timestamp, actor · target ·
// result, details. The public API has no audit read route (ADR-0164).
export function SimulatedAuditEvents() {
  const { t } = useAppTranslation();
  return (
    <section className={simulatedPanelClass} aria-labelledby="simulated-audit-title">
      <header className={simulatedPanelHeadingClass}>
        <h3 id="simulated-audit-title">{t("simulated.audit.title")}</h3>
        <SimulatedBadge />
      </header>
      <p className={simulatedPanelNoteClass}>{t("simulated.audit.note")}</p>
      <ul className={simulatedEventListClass}>
        {simulatedAuditEvents.map((event) => (
          <li key={event.id} className={simulatedEventClass}>
            <div className={simulatedEventTopClass}>
              <code>{event.eventType}</code>
              <time dateTime={event.timestamp}>{event.timestamp}</time>
            </div>
            <p>
              {t("simulated.audit.actor")}: {event.actor} · {t("simulated.audit.target")}: {event.target} · {t("simulated.audit.outcome")}: {t(`simulated.audit.outcomes.${event.outcome}`)}
            </p>
            <p>{JSON.stringify(event.details)}</p>
          </li>
        ))}
      </ul>
    </section>
  );
}
