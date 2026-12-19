// The security center's findings and limitations, in Tailwind utilities on the design tokens
// (ADR-0166, ADR-0167, family 11). Each string is the rule of styles.css it replaces, declaration
// for declaration (section 07), set on the element itself rather than reached as a descendant: the
// list, each finding, a finding's title and its account id, the reasons of a finding.
//
// The last finding's border stays a shorthand (`[border-bottom:0]`): `border-b-0` sets the width
// only, and leaves the style and the color the rule reset (the bench shows 218 differences).
export const securityFindingsClass = "grid gap-[0.65rem] m-0 p-0 list-none";
export const securityFindingClass = "grid gap-[0.35rem] py-[0.9rem] px-0 border-b border-b-edge last:[border-bottom:0]";
export const securityFindingTitleClass = "[@media(max-width:760px)]:[align-items:flex-start] [@media(max-width:760px)]:flex-col";
export const securityFindingIdClass = "[overflow-wrap:anywhere]";
// The finding's protocol and target under its title: `.cell-note` of styles.css (family 43), its only use.
export const securityFindingTargetClass = "[display:block] [margin-top:0.2rem] [font-size:0.76rem] [color:var(--ob-color-text-tertiary)]";
export const securityReasonsClass = "grid gap-[0.65rem] m-0 py-0 pr-0 pl-[1.1rem] list-disc text-danger-strong text-[0.86rem]";
export const securityLimitationsClass = "text-fg-secondary text-[0.9rem]";
