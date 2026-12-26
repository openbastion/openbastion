import { ApiError } from "./api";
import { unmetOf } from "./conditions";
import { useAppTranslation } from "./i18n";
import { InlineNotice } from "./ui/InlineNotice";

// API-aware application wrapper; the shared primitive only owns presentation and live-region semantics.
export function Notice({ error, ok }: { error?: unknown; ok?: string }) {
  const { t } = useAppTranslation();
  const unmet = unmetOf(error);
  if (unmet) return <InlineNotice tone="danger">{t("conditions.refused", { why: unmet.map((kind) => t(`conditions.why.${kind}`)).join(" ; ") })}</InlineNotice>;
  if (error) {
    const msg = error instanceof ApiError ? `${error.status} — ${error.message}` : String((error as Error)?.message ?? error);
    return <InlineNotice tone="danger">{msg}</InlineNotice>;
  }
  if (ok) return <InlineNotice tone="success">{ok}</InlineNotice>;
  return null;
}
