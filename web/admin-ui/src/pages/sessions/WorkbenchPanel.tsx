import { lazy, Suspense } from "react";
import { Button, sectionHeadingClass } from "@openbastion/ui";
import { ApiError } from "../../shared/api";
import { useAppTranslation } from "../../shared/i18n";
import { useSignedIn } from "../../shared/session";

// The editor comes with it, and only with it.
const Workbench = lazy(() => import("@openbastion/workbench").then((module) => ({ default: module.Workbench })));

// The database workbench of a session (ADR-0237): the shared workbench, given a connection by this
// application's API. Each new connection is one POST /connect, on a click.
export function WorkbenchPanel({ sessionId, onClose }: { sessionId: string; onClose: () => void }) {
  const { t, i18n } = useAppTranslation();
  const { api } = useSignedIn();
  return (
    <section aria-labelledby="session-workbench-title" className="grid gap-3 min-w-0 mt-4">
      <div data-slot="section-heading" className={sectionHeadingClass}>
        <h3 id="session-workbench-title">{t("workbench.title")}</h3>
        <Button type="button" variant="secondary" onClick={onClose}>{t("workbench.close")}</Button>
      </div>
      <Suspense fallback={<p role="status">{t("workbench.loading")}</p>}>
        <Workbench
          connect={() => api.connectWorkbench(sessionId)}
          language={i18n.language === "en" ? "en" : "fr"}
          describe={(problem) => (problem instanceof ApiError ? `${problem.status} — ${problem.message}` : t("workbench.refused"))}
        />
      </Suspense>
    </section>
  );
}
