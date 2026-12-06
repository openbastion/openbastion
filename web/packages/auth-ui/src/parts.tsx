import { ReactNode } from "react";

// Small pieces shared by the screens of the package. Styles are Tailwind utilities whose theme is
// the design tokens (ADR-0166): no colour, space or size of their own. Pictograms are drawn with
// the current colour; @openbastion/icons is used where it has the shape.

export const join = (...c: (string | false | null | undefined)[]) => c.filter(Boolean).join(" ");

// The hover is written with the primary variant's own prefix: tailwind-merge then replaces the
// variant's (the theme's accent) instead of keeping both, where :hover:not(:disabled) would win.
// A disabled button keeps its rest colours under the pointer: styles.css sets button:hover for
// every button, disabled or not, and an element-and-pseudo-class rule outranks a utility.
export const submitClass = "w-full min-h-mfa-submit-height text-md font-semibold text-login-panel-text bg-login-primary border-login-primary rounded-login-control [&:hover:not(:disabled)]:text-login-panel-text [&:hover:not(:disabled)]:bg-login-primary-strong [&:hover:not(:disabled)]:border-login-primary-strong [&:hover:disabled]:bg-login-primary [&:hover:disabled]:border-login-primary";
// The hover of a ghost or secondary button inside the card: the page's light tokens, not the
// theme's (surface-muted turns dark in the dark theme), with the variant's prefix so that it replaces it.
export const ghostHoverClass = "[&:hover:not(:disabled)]:bg-login-canvas [&:hover:not(:disabled)]:border-transparent [&:hover:disabled]:bg-transparent [&:hover:disabled]:border-transparent";
export const secondaryClass = "w-full min-h-mfa-submit-height text-md font-semibold rounded-login-control";
export const linkClass = "justify-self-center text-sm font-medium text-login-accent";
export const hintClass = "m-0 text-md leading-normal text-login-muted";
// A field of the sign-in card, on the light tokens of the page (the reference's login field).
export const fieldClass = "w-full min-h-[var(--ob-login-control-height)] rounded-login-control border-login-border bg-login-surface text-login-text placeholder:text-login-muted";
export const labelClass = "grid gap-2 text-sm font-semibold text-login-text";

type Glyph = "back" | "key" | "phone" | "eye" | "eye-off" | "alert" | "clock";

const paths: Record<Glyph, ReactNode> = {
  back: <path d="M10.5 3.5 6 8l4.5 4.5M6.5 8H14" />,
  key: (
    <>
      <circle cx="5.5" cy="10.5" r="3" />
      <path d="m7.6 8.4 6-6M11.5 4.5l2 2M9.5 6.5l1.5 1.5" />
    </>
  ),
  phone: (
    <>
      <rect x="4" y="1.5" width="8" height="13" rx="1.5" />
      <path d="M7 12.5h2" />
    </>
  ),
  eye: (
    <>
      <path d="M1.5 8S4 3.5 8 3.5 14.5 8 14.5 8 12 12.5 8 12.5 1.5 8 1.5 8Z" />
      <circle cx="8" cy="8" r="2" />
    </>
  ),
  "eye-off": <path d="M2 2l12 12M6.6 3.7A6.8 6.8 0 0 1 8 3.5c4 0 6.5 4.5 6.5 4.5a11 11 0 0 1-1.9 2.4M10.1 10.2A2 2 0 0 1 5.8 7.9M4 5.3A11 11 0 0 0 1.5 8S4 12.5 8 12.5a6.4 6.4 0 0 0 2.9-.7" />,
  alert: (
    <>
      <circle cx="8" cy="8" r="6.5" />
      <path d="M8 4.8v3.7M8 11v.2" />
    </>
  ),
  clock: (
    <>
      <circle cx="8" cy="8" r="6.5" />
      <path d="M8 4.5V8l2.5 1.5" />
    </>
  ),
};

export function Icon({ glyph, className }: { glyph: Glyph; className?: string }) {
  return (
    <svg viewBox="0 0 16 16" aria-hidden="true" className={join("size-4 shrink-0", className)} fill="none" stroke="currentColor" strokeWidth={1.5} strokeLinecap="round" strokeLinejoin="round">
      {paths[glyph]}
    </svg>
  );
}

// The step's pictogram: a security key, in the tinted square of the reference design.
export function StepMark() {
  return (
    <div aria-hidden="true" className="mb-6 md:mb-8 grid size-mfa-icon-size place-items-center rounded-xl bg-login-assurance text-login-text">
      <svg viewBox="0 0 28 28" className="size-7" fill="none" stroke="currentColor" strokeWidth={1.65} strokeLinecap="round" strokeLinejoin="round">
        <rect x="5.5" y="3.5" width="10" height="19" rx="2" />
        <path d="M8.5 19.5h4M19 8c2 2.4 2 5.6 0 8M22 5.5c3.7 4.2 3.7 9.8 0 14" />
      </svg>
    </div>
  );
}

export function Heading({ title, description }: { title: string; description?: string }) {
  return (
    <header className="mb-6 md:mb-mfa-heading-account-gap">
      <h1 className="m-0 mb-mfa-heading-description-gap text-2xl md:text-mfa-heading font-bold leading-tight text-login-text">{title}</h1>
      {description ? <p className={hintClass}>{description}</p> : null}
    </header>
  );
}
