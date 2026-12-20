import { ReactNode } from "react";
import { useAppTranslation } from "../i18n";
import { cn, hintClass, pageActionsClass, pageClass, pageHeaderClass, pageHeadingClass, pageHintsClass, pageHintsSummaryClass, pageSubtitleClass } from "@openbastion/ui";

// The frame of every signed-in screen (@openbastion/ui page classes, `data-slot="page"`, `"page-header"`, `"hint"`). Hints
// are what an operator must know before acting on the screen, never a tour of it.
export function AdminPage({
  title,
  subtitle,
  hints = [],
  actions,
  children,
  className,
}: {
  title: string;
  // The reference screens put one sentence under the title: what the screen is, in the product's
  // own words. It replaces nothing else — the hints below stay what an operator must know.
  subtitle?: ReactNode;
  hints?: ReactNode[];
  actions?: ReactNode;
  children?: ReactNode;
  // A screen's own layout of the frame (the dashboard's spacing, title and hint): `cn` drops the
  // frame's utilities it replaces.
  className?: string;
}) {
  return (
    <section data-slot="page" className={cn(pageClass, className)}>
      <PageHead title={title} subtitle={subtitle} hints={hints} actions={actions} />
      {children}
    </section>
  );
}

// A screen with several consignations keeps them one gesture away instead of pushing the data it
// exists to show below the fold: one hint stays visible, three become a disclosure.
export function PageHead({
  title,
  subtitle,
  hints = [],
  actions,
}: {
  title: string;
  subtitle?: ReactNode;
  hints?: ReactNode[];
  actions?: ReactNode;
}) {
  const { t } = useAppTranslation();
  return (
    <header data-slot="page-header" className={pageHeaderClass}>
      <div data-slot="page-heading" className={pageHeadingClass}>
        {/* The page's one h1: the navigation's group titles are h2, so the outline reads page, then
            groups. Its size and weight are pinned to what the <h2> computed, so no screen moves. */}
        <h1 tabIndex={-1} data-confirm-focus-fallback className="[font-size:var(--ob-font-size-page-title)] [font-weight:var(--ob-font-weight-semibold)]">{title}</h1>
        {actions ? <div data-slot="page-actions" className={pageActionsClass}>{actions}</div> : null}
      </div>
      {subtitle ? <p data-slot="page-subtitle" className={pageSubtitleClass}>{subtitle}</p> : null}
      {hints.length > 1 ? (
        <details data-slot="page-hints" className={pageHintsClass}>
          <summary className={pageHintsSummaryClass}>{t("common.hints", { count: hints.length })}</summary>
          {hints.map((hint, i) => (
            <p data-slot="hint" className={hintClass} key={i}>
              {hint}
            </p>
          ))}
        </details>
      ) : (
        hints.map((hint, i) => (
          <p data-slot="hint" className={hintClass} key={i}>
            {hint}
          </p>
        ))
      )}
    </header>
  );
}
