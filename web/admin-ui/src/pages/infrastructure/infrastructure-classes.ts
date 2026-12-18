// The Infrastructure screen (section 19 of styles.css, docs/ui/reference-screens/openbastion-infrastructure.svg),
// as Tailwind utilities on the design tokens (ADR-0166, ADR-0167, family 32). Each class keeps the weight of
// the rule it replaces: a descendant rule becomes a variant of its parent, and the narrow-viewport rules become
// `[@media(max-width:…)]:` variants, which Tailwind writes after the plain utilities, as the media blocks came
// after the rules they adjusted. A modifier class that replaced its base by the order of styles.css is composed
// after it by `cn` (tailwind-merge), which drops the base utilities it replaces.

// The indicator cards are taller here: `[data-slot="reference-metric"]` under the grid (0,2,0), as before.
export const infrastructureMetricsClass = "[&_[data-slot=reference-metric]]:min-h-[7.625rem]";

// The topology and the cluster health side by side; one column at 1100 px.
export const infrastructurePanelsClass =
  "grid grid-cols-[minmax(0,1.973fr)_minmax(0,1fr)] gap-[1.25rem] items-stretch min-w-0 [@media(max-width:1100px)]:grid-cols-[minmax(0,1fr)]";

// The access path: identities, a link, the bastion, a branch, the targets; one column at 760 px, without the
// link, the branch and the targets' connectors.
export const topologyFlowClass = [
  "grid grid-cols-[minmax(0,0.95fr)_2.75rem_minmax(0,1fr)_2.75rem_minmax(0,1.15fr)] items-center [margin:1.4rem_0_0.4rem]",
  "[@media(max-width:760px)]:grid-cols-[minmax(0,1fr)] [@media(max-width:760px)]:gap-[0.6rem]",
].join(" ");
// A node, its value and its detail. A value the API cannot give carries `data-unavailable`: the node's
// `[&_[data-unavailable]]:` (0,2,0) wins over the value's and the detail's colour (0,1,1), as
// `.topology-node .is-unavailable` did.
export const topologyNodeClass = [
  "grid gap-[0.35rem] [padding:0.85rem_1rem] bg-surface-muted border border-edge rounded-[var(--ob-radius-lg)]",
  "[&_strong]:text-fg [&_strong]:text-[0.875rem] [&_small]:text-fg-secondary [&_small]:text-[0.7rem]",
  "[&_[data-unavailable]]:text-fg-tertiary",
].join(" ");
// The bastion, on the chrome card: composed after the node by `cn`.
export const topologyNodeBastionClass =
  "bg-[var(--ob-color-chrome-card)] border-[color:var(--ob-color-chrome-card)] [&_strong]:text-chrome-fg [&_small]:text-chrome-accent [&_small]:font-[500]";
// A target, with its connector to the branch on the left: composed after the node by `cn`.
export const topologyNodeTargetClass = [
  "relative before:content-[''] before:absolute before:top-[50%] before:right-[100%] before:w-[1.5rem] before:h-[2px] before:bg-accent",
  "[@media(max-width:760px)]:before:hidden",
].join(" ");
export const topologyTargetsClass = "grid gap-[0.85rem]";
export const topologyLinkClass = "h-[2px] bg-accent [@media(max-width:760px)]:hidden";
export const topologyBranchClass = [
  "relative self-stretch [@media(max-width:760px)]:hidden",
  "before:content-[''] before:absolute before:top-[14%] before:bottom-[14%] before:left-0 before:w-[2px] before:bg-accent",
].join(" ");

// The cluster health: one row per resource, its name and value, and an empty track. A value the API cannot
// give carries `data-unavailable`: `[&_[data-unavailable]]:` (0,2,0) on the list wins over the head's
// `[&_strong]:` (0,1,1), as `.cluster-health .is-unavailable` did.
export const clusterHealthClass = "grid gap-[1.15rem] mt-[1.15rem] [&_[data-unavailable]]:text-fg-tertiary [&_[data-unavailable]]:font-[600]";
export const clusterHealthRowClass = "grid gap-[0.5rem]";
export const clusterHealthHeadClass = [
  "flex items-baseline justify-between gap-[1rem] text-fg-secondary text-[length:var(--ob-reference-row-description-size)]",
  "[&_strong]:text-fg [&_strong]:font-[700]",
].join(" ");
export const clusterHealthTrackClass = "block h-[5px] bg-surface-subtle rounded-[2.5px]";
// The latency fact under the rows: composed after the facts list by `cn`, its margin in place of the list's.
export const clusterHealthLatencyClass = "[margin:1.25rem_0_0.5rem] pt-[1rem] [border-top:1px_solid_var(--ob-color-bg-surface-muted)]";

// The connectors card has no side padding: its table reaches the card's edges, and its head and foot are
// inset (referenceCardInsetHeadAndFootClass). Composed after the card by `cn`, this padding takes the place
// of the card's own `[padding:1.35rem_var(--ob-reference-card-padding-x)_0]`, without its sides.
export const infrastructureConnectorsClass = "[padding:1.35rem_0_0]";
// The table's one row while the API has no route for connectors: the cell (`data-slot="table-empty"`) drops
// the row height and wraps; `[&_tbody_td[data-slot=table-empty]]:` (0,2,2) wins over the reference table's
// `[&_tbody_td]:` (0,1,2), as `.infrastructure-table tbody td.infrastructure-table-empty` did.
export const infrastructureTableClass =
  "[&_tbody_td[data-slot=table-empty]]:h-auto [&_tbody_td[data-slot=table-empty]]:[padding:1.5rem_var(--ob-reference-card-padding-x)] [&_tbody_td[data-slot=table-empty]]:whitespace-normal";
export const infrastructureTableEmptyClass = [
  "[&_strong]:block [&_strong]:text-fg [&_strong]:text-[0.8rem]",
  "[&_span]:block [&_span]:max-w-[62ch] [&_span]:mt-[0.35rem] [&_span]:text-fg-secondary [&_span]:text-[0.75rem] [&_span]:leading-[1.5]",
].join(" ");
