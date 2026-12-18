import { type ReactNode } from "react";
import { cn } from "../lib/cn";
import { hintClass, pageActionsClass, pageClass, pageHeaderClass, pageHeadingClass, pageHintsClass, pageHintsSummaryClass, pageSubtitleClass } from "../lib/page-classes";

export type AppPageHeadProps = {
  title: string;
  subtitle?: ReactNode;
  hints?: ReactNode[];
  // The disclosure summary when more than one hint is given. The shell has no translation
  // layer: the application passes the label it wants.
  hintsLabel?: string;
  actions?: ReactNode;
};

export function AppPageHead({ title, subtitle, hints = [], hintsLabel = "Consignations", actions }: AppPageHeadProps) {
  return (
    <header data-slot="page-header" className={pageHeaderClass}>
      <div data-slot="page-heading" className={pageHeadingClass}>
        <h2 tabIndex={-1} data-confirm-focus-fallback>{title}</h2>
        {actions ? <div data-slot="page-actions" className={pageActionsClass}>{actions}</div> : null}
      </div>
      {subtitle ? <p data-slot="page-subtitle" className={pageSubtitleClass}>{subtitle}</p> : null}
      {hints.length > 1 ? (
        <details data-slot="page-hints" className={pageHintsClass}>
          <summary className={pageHintsSummaryClass}>{hintsLabel}</summary>
          {hints.map((hint, index) => (
            <p data-slot="hint" className={hintClass} key={index}>{hint}</p>
          ))}
        </details>
      ) : (
        hints.map((hint, index) => (
          <p data-slot="hint" className={hintClass} key={index}>{hint}</p>
        ))
      )}
    </header>
  );
}

export type AppPageProps = AppPageHeadProps & {
  children?: ReactNode;
  className?: string;
};

// The frame of a signed-in screen: one heading, the actions that belong to it, the hints an
// operator must know before acting, then the screen itself.
export function AppPage({ children, className, ...head }: AppPageProps) {
  return (
    <section data-slot="page" className={cn(pageClass, className)}>
      <AppPageHead {...head} />
      {children}
    </section>
  );
}
