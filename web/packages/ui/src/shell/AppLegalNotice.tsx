export type AppLegalNoticeLink = { href: string; label: string };

export type AppLegalNoticeProps = {
  // The licence line itself: the same words in every language, the application's own string.
  notice: string;
  // The footer's accessible name.
  label: string;
  // The links' accessible name.
  linksLabel: string;
  // The source and the licence text, already resolved by the application (legalSource).
  links: AppLegalNoticeLink[];
};

// The AGPL source and licence notice (ADR-0167, family 19), the shell's third grid item in both
// applications. On its own (the OIDC callback) it is a wrapping row; in the workspace grid it is the
// content column's second row, at the weight of the grid's attribute rule it replaces. The dark theme
// keeps its own weight (0,3,0 and 0,3,1).
export const legalNoticeClass = [
  "flex items-center justify-between flex-wrap [gap:0.5rem_1rem] py-[0.75rem] px-[clamp(1rem,3vw,2rem)]",
  // The secondary text token, not the tertiary one: the tertiary is 2.4:1 on light surfaces, under
  // WCAG AA, and the licence line has to be readable (docs/ui/audit-ux-ui-2026-12.md, C9).
  "[border-top:1px_solid_var(--ob-color-border-subtle)] text-fg-secondary bg-surface text-[0.76rem]",
  "[&_nav]:flex [&_nav]:flex-wrap [&_nav]:[gap:0.35rem_1rem] [&_a]:text-accent-strong",
  "[@media(max-width:600px)]:items-start [@media(max-width:600px)]:flex-col",
  "[:root[data-theme=dark]_&]:bg-surface [:root[data-theme=dark]_&]:[border-color:var(--ob-color-border-subtle)] [:root[data-theme=dark]_&_a]:text-accent",
  "[[data-slot=app-workspace]>&]:[grid-column:2/-1] [[data-slot=app-workspace]>&]:[grid-row:2] [[data-slot=app-workspace]>&]:self-stretch [[data-slot=app-workspace]>&]:justify-self-stretch",
  "[[data-slot=app-workspace]>&]:box-border [[data-slot=app-workspace]>&]:w-full [[data-slot=app-workspace]>&]:max-w-none [[data-slot=app-workspace]>&]:min-w-0 [[data-slot=app-workspace]>&]:min-h-[3.5rem]",
  "[[data-slot=app-workspace]>&]:[padding:0.75rem_clamp(1rem,2.25vw,2rem)] [[data-slot=app-workspace]>&]:text-fg-secondary [[data-slot=app-workspace]>&]:bg-surface",
  "[[data-slot=app-workspace]>&]:[border-top:1px_solid_var(--ob-color-border-subtle)] [[data-slot=app-workspace]>&_a]:text-accent-strong [[data-slot=app-workspace]>&_nav]:min-w-0",
].join(" ");

// The shell renders structure only (ADR-0137 §8): the words and the addresses are the
// application's, so the same footer serves the Admin UI and the User Portal.
export function AppLegalNotice({ notice, label, linksLabel, links }: AppLegalNoticeProps) {
  return (
    <footer data-slot="legal-notice" className={legalNoticeClass} aria-label={label}>
      <span>{notice}</span>
      <nav aria-label={linksLabel}>
        {links.map((link) => (
          <a key={link.href} href={link.href} target="_blank" rel="noopener noreferrer">{link.label}</a>
        ))}
      </nav>
    </footer>
  );
}
