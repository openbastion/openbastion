import { createContext, ReactNode, useContext } from "react";
import { cn, visuallyHiddenClass } from "@openbastion/ui";
import {
  referenceCardClass,
  referenceCardFootClass,
  referenceCardHeadClass,
  referenceCardHeadingClass,
  referenceCardRowsClass,
  referenceCardSubtitleClass,
  referenceCardTitleClass,
  referenceFactClass,
  referenceFactLabelClass,
  referenceFactValueClass,
  referenceFactsClass,
  referenceRowClass,
  referenceRowCopyClass,
  referenceRowDescriptionClass,
  referenceRowMarkClass,
  referenceRowTitleClass,
  referenceStateClass,
  referenceSwitchClass,
  referenceSwitchKnobClass,
  type ReferenceCardTone,
} from "./reference-classes";

// The tone of the card and the layout of its facts are the component's own props: each element
// takes the classes of its state from them (ADR-0167, family 27), instead of a descendant rule
// of the card that had to outweigh the element's own rule.
const ReferenceCardToneContext = createContext<ReferenceCardTone>("surface");
const ReferenceFactsStackedContext = createContext(false);

// The cards of the reference screens that pair a capability list with a side panel
// (docs/ui/reference-screens/openbastion-parametres*.svg, openbastion-infrastructure.svg):
// one 12px rounded surface, a title, one sentence saying what it covers, then its rows.
export function ReferenceCard({
  title,
  subtitle,
  badge,
  footer,
  tone = "surface",
  className,
  // The reference has one card without a visible title (the note in Sécurité): keep its name for
  // assistive technology without adding a heading the mockup does not show.
  hideTitle = false,
  children,
}: {
  title: string;
  subtitle?: ReactNode;
  badge?: ReactNode;
  footer?: ReactNode;
  tone?: ReferenceCardTone;
  className?: string;
  hideTitle?: boolean;
  children?: ReactNode;
}) {
  return (
    <ReferenceCardToneContext.Provider value={tone}>
      <section className={cn(referenceCardClass[tone], className)} aria-label={title}>
        <header className={referenceCardHeadClass}>
          <div className={referenceCardHeadingClass}>
            {/* The title's own margin wins over the visually hidden one, as the heading rule did. */}
            <h3 className={cn(hideTitle && visuallyHiddenClass, referenceCardTitleClass[tone])}>{title}</h3>
            {subtitle ? <p className={referenceCardSubtitleClass[tone]}>{subtitle}</p> : null}
          </div>
          {badge}
        </header>
        {children ? <div className={referenceCardRowsClass}>{children}</div> : null}
        {footer ? <p className={referenceCardFootClass[tone]}>{footer}</p> : null}
      </section>
    </ReferenceCardToneContext.Provider>
  );
}

// A row of a reference card: a round mark, a title, one line of detail, and the state on the
// right. Every capability list of the settings and infrastructure screens has this shape.
export function ReferenceRow({
  mark,
  title,
  description,
  badge,
  children,
}: {
  mark?: ReactNode;
  title: string;
  description?: ReactNode;
  badge?: ReactNode;
  children?: ReactNode;
}) {
  return (
    <div className={referenceRowClass}>
      {mark ? <span className={referenceRowMarkClass} aria-hidden="true">{mark}</span> : null}
      <div className={referenceRowCopyClass}>
        <p className={referenceRowTitleClass}>{title}</p>
        {description ? <p className={referenceRowDescriptionClass}>{description}</p> : null}
        {children}
      </div>
      {badge}
    </div>
  );
}

// The state pill of those rows (PAR RÔLE, SUPPORTÉ, INTÉGRÉ, ACTIF, REQUIS, LIVRÉ, DISPONIBLE).
// `quiet` is for a state the public API cannot confirm: the pill keeps its place, the label says
// what is unknown instead of claiming a capability.
export function ReferenceState({
  tone = "accent",
  children,
}: {
  tone?: "accent" | "success" | "quiet" | "chrome";
  children: ReactNode;
}) {
  return <span className={referenceStateClass[tone]}>{children}</span>;
}

// A label/value pair of the side panels (Votre instance, État de sécurité, Architecture des
// échanges). The value is an em dash when no public contract produces it.
export function ReferenceFacts({ stacked = false, className, children }: { stacked?: boolean; className?: string; children: ReactNode }) {
  return (
    <ReferenceFactsStackedContext.Provider value={stacked}>
      <dl className={cn(referenceFactsClass, className)}>{children}</dl>
    </ReferenceFactsStackedContext.Provider>
  );
}

export function ReferenceFact({ label, value, unavailable = false }: { label: string; value: ReactNode; unavailable?: boolean }) {
  const tone = useContext(ReferenceCardToneContext);
  const stacked = useContext(ReferenceFactsStackedContext);
  return (
    <div className={stacked ? referenceFactClass.stacked : referenceFactClass.inline}>
      <dt className={tone === "chrome" ? referenceFactLabelClass.chrome : referenceFactLabelClass.surface}>{label}</dt>
      <dd className={referenceFactValueClass({ chrome: tone === "chrome", stacked, unavailable })}>{value}</dd>
    </div>
  );
}

// A switch drawn in its reference position. Nothing here is a control: the value it shows is
// declared at deployment, so the screen exposes no state to toggle (no public write route).
export function ReferenceSwitch({ checked, label }: { checked: boolean; label: string }) {
  return (
    <span className={checked ? referenceSwitchClass.on : referenceSwitchClass.off} data-checked={checked ? "true" : "false"} role="img" aria-label={label}>
      <span className={checked ? referenceSwitchKnobClass.on : referenceSwitchKnobClass.off} aria-hidden="true" />
    </span>
  );
}
