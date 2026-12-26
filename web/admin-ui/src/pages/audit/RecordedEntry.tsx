import type { RecordedEntry as Entry } from "../../shared/api";
import { useAppTranslation } from "../../shared/i18n";

// What was typed, as text: a line of a shell, or a statement of a database session and, after it, how
// it ended (ADR-0237). An outcome never says what the database answered: that is not recorded.
export function RecordedEntry({ entry }: { entry: Entry }) {
  const { t, i18n } = useAppTranslation();
  if (entry.kind === "outcome" && entry.outcome) {
    const { state, rows, durationMs, code } = entry.outcome;
    return (
      <span>
        {t("recording.outcome.of", { number: entry.statement })} {t(`recording.outcome.state.${state}`)}
        {" · "}{t("recording.outcome.rows", { count: rows, shown: rows.toLocaleString(i18n.language) })}{" · "}{durationMs.toLocaleString(i18n.language)} ms{code ? <> · <code>{code}</code></> : null}
      </span>
    );
  }
  return <>{entry.kind === "statement" ? <span>{t("recording.outcome.statement", { number: entry.statement })} </span> : null}<code className="whitespace-pre-wrap [overflow-wrap:anywhere]">{entry.command}</code></>;
}
