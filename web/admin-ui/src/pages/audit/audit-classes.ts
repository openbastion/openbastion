// The "Audit & conformité" screen (section 17 of styles.css, docs/ui/reference-screens/
// openbastion-audit-conformite.svg), as Tailwind utilities on the design tokens (ADR-0166, ADR-0167,
// family 31). Each class keeps the weight of the rule it replaces: a descendant rule becomes a variant of
// its parent, and the narrow-viewport rules become `[@media(max-width:…)]:` variants, which Tailwind writes
// after the plain utilities, as the media blocks came after the rules they adjusted.

// The two panels side by side, the coverage twice as wide as the recommendations; one column at 1080 px.
export const auditPanelsClass =
  "grid grid-cols-[minmax(0,1.97fr)_minmax(0,1fr)] gap-[1.25rem] items-stretch min-w-0 [@media(max-width:1080px)]:grid-cols-[minmax(0,1fr)]";

// The coverage panel (a surface and a reference panel), its title and the note under it.
export const auditCoverageClass = [
  "grid [align-content:start] gap-[0.4rem] [padding:1.25rem_1.5rem] [@media(max-width:760px)]:[padding:1rem]",
  "[&_h3]:text-[0.95rem] [&_h3]:font-[700]",
].join(" ");
export const auditPanelNoteClass = "text-fg-tertiary text-[0.72rem]";

// One cell per framework: its name, a value the API does not give (a dash), an empty track and why.
export const auditCoverageGridClass =
  "grid grid-cols-[repeat(3,minmax(0,1fr))] gap-[1.5rem] mt-[1.1rem] [@media(max-width:760px)]:grid-cols-[minmax(0,1fr)] [@media(max-width:760px)]:gap-[1rem]";
export const auditCoverageItemClass = "grid [align-content:start] gap-[0.35rem] min-w-0";
export const auditCoverageLabelClass = "text-fg-secondary text-[0.72rem] font-[600]";
export const auditCoverageValueClass =
  "text-fg-tertiary text-[length:var(--ob-reference-metric-value-size-compact)] font-[weight:var(--ob-font-weight-bold)] tracking-[var(--ob-reference-metric-value-tracking)] leading-[1.05] tabular-nums";
export const auditCoverageTrackClass = "h-[5px] rounded-[var(--ob-radius-pill)] bg-edge";
export const auditCoverageDetailClass = "text-fg-tertiary text-[0.72rem]";
export const auditPanelFootnoteClass = "mt-[0.9rem] text-fg-tertiary text-[0.7rem] leading-[1.5]";

// The dark card of the reference: what to fix, computed from the accounts the Vault returns.
export const auditRecommendationsClass = [
  "flex flex-col min-w-0 [padding:1.25rem_1.5rem] [@media(max-width:760px)]:[padding:1rem]",
  "text-[color:var(--ob-color-audit-panel-text)] bg-[var(--ob-color-audit-panel)]",
  "rounded-[var(--ob-reference-card-radius)] [box-shadow:var(--ob-shadow-sm)]",
].join(" ");
export const auditRecommendationsHeadingClass =
  "flex [align-items:flex-start] justify-between gap-[1rem] [&_h3]:text-[color:var(--ob-color-audit-panel-text)] [&_h3]:text-[0.95rem]";
export const auditRecommendationsBadgeClass = [
  "[padding:0.2rem_0.45rem] text-[color:var(--ob-color-audit-panel-accent)] bg-[var(--ob-color-audit-panel-raised)]",
  "[border:1px_solid_var(--ob-color-audit-panel-outline)] rounded-[var(--ob-radius-md)] text-[0.7rem] font-[700]",
].join(" ");
// The last recommendation has no rule under it: `:last-of-type` among the card's `div`s, as before.
export const auditRecommendationClass = [
  "grid gap-[0.25rem] [padding:0.9rem_0] [border-bottom:1px_solid_var(--ob-color-audit-panel-border)] [&:last-of-type]:[border-bottom:0]",
  "[&_strong]:text-[color:var(--ob-color-audit-panel-text)] [&_strong]:text-[0.78rem] [&_strong]:font-[600]",
  "[&_span]:text-[color:var(--ob-color-audit-panel-muted)] [&_span]:text-[0.7rem] [&_span]:leading-[1.45]",
].join(" ");
export const auditRecommendationsStateClass = "mt-[1rem] text-[color:var(--ob-color-audit-panel-muted)] text-[0.72rem]";

// The card's link to the accounts: a ghost Button. `cn` (tailwind-merge) puts these utilities in place of
// the Button's own (its padding, colour, background, size, weight, height and line height), as
// `.audit-recommendations-link` and `[data-slot="button"].audit-recommendations-link` won over them. Its
// focus indicator replaces the Button's under the same variant. The Button's hover colour and background,
// `[&:hover:not(:disabled)]:` (0,3,0), still win over the link's colour on hover, as they did. The Button
// already inherits the font (`inherit-font`) and sets the pointer; its line height is inherited here, as
// `font: inherit` did.
export const auditRecommendationsLinkClass = [
  "self-end mt-auto [@media(max-width:1080px)]:mt-[1rem] p-0 min-h-0",
  "text-[color:var(--ob-color-audit-panel-accent)] bg-transparent [border:0]",
  "text-[0.72rem] font-[600] leading-[inherit]",
  "[&:hover]:underline focus-visible:[outline:2px_solid_var(--ob-color-audit-panel-accent)] focus-visible:[outline-offset:2px]",
].join(" ");

// The journal's one row while this screen does not read it (ADR-0212): a title and why, centred. The padding the
// rule gave this cell (0,1,0) never applied, the reference table's `[&_tbody_td]:` (0,1,2) winning over
// it: it is not written again.
export const auditJournalStateClass = [
  "text-center",
  "[&_strong]:block [&_strong]:mb-[0.35rem] [&_strong]:text-fg [&_strong]:text-[0.85rem]",
  "[&_p]:max-w-[62ch] [&_p]:[margin:0_auto] [&_p]:text-fg-secondary [&_p]:text-[0.78rem] [&_p]:leading-[1.55]",
].join(" ");
