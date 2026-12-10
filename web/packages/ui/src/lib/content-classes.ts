// Content, notification and table primitives in Tailwind utilities on the design tokens (ADR-0166,
// ADR-0167, family 6). Each string is the rule of primitives.css it replaces, declaration for
// declaration, with the conversions of navigation-classes.ts (`[border:0]`, `[&:hover]:`,
// `inherit-font`, `[@media(…)]:` written whole), and three more:
// - `border: 1px solid …; border-left: 3px solid …` is `border border-edge border-l-[3px] border-l-accent`:
//   Tailwind writes the side after the whole border, and tailwind-merge lets a caller's border colour
//   replace both, as the cascade did.
// - A centred toaster keeps `[transform:translateX(-50%)]`: Tailwind's translate utilities set
//   `translate`, a different property. (A utility named in a comment is built too: the scanner reads
//   comments.)
// - A resizable step is one class per width and per height, written whole for the scanner. The
//   variant `[&:is([data-axis=horizontal],[data-axis=both])]` matches the rule's axis list at its
//   specificity: `.ob-resizable[data-axis][data-size]` was (0,3,0), and so is each class.
// Descendant rules (a chart's caption and drawing, the last row's cells, a body row under the
// pointer) stay in primitives.css, by attribute, at the specificity they had (ADR-0167).
const focusRing = "focus-visible:[outline:2px_solid_var(--ob-color-focus)] focus-visible:[outline-offset:2px]";
const inheritFont = "inherit-font font-[weight:inherit] leading-[inherit]";

export const calendarClass = `min-h-[2.5rem] max-w-full py-[0.45rem] px-[0.65rem] text-fg bg-surface border border-edge-control rounded-sm ${inheritFont} text-[length:inherit] forced-colors:border-[color:CanvasText]`;

export const carouselClass = "grid min-w-0 gap-[0.65rem]";
export const carouselViewportClass = "min-w-0 overflow-hidden";
export const carouselSlideClass = "min-w-0";
export const carouselControlsClass = "flex items-center justify-between gap-[0.75rem] text-fg-tertiary text-[0.78rem]";
export const carouselControlClass = `min-h-[2.1rem] py-[0.35rem] px-[0.65rem] text-fg-secondary bg-surface border border-edge-control rounded-sm ${inheritFont} text-[length:inherit] cursor-pointer disabled:opacity-[0.45] disabled:cursor-not-allowed`;

// Its caption and drawing are reached by rules of primitives.css (descendants, by attribute).
export const chartClass = "grid min-w-0 gap-[0.5rem] m-0 p-[0.9rem] bg-surface border border-edge rounded-md forced-colors:border-[color:CanvasText]";
// The forced-colours rule set fill and stroke on both marks: the line, drawn `fill="none"`, is filled
// in forced colours. Kept as it was; the conversion changes no rendering.
export const chartBarClass = "fill-accent forced-colors:fill-[color:Highlight] forced-colors:stroke-[color:Highlight]";
export const chartLineClass = "stroke-accent [stroke-width:2.5] [stroke-linecap:round] [stroke-linejoin:round] forced-colors:fill-[color:Highlight] forced-colors:stroke-[color:Highlight]";
export const chartLabelClass = "fill-fg-tertiary text-[8px]";

export const resizableClass = [
  "min-w-[4rem] min-h-[var(--ob-login-submit-height)] max-w-full max-h-[80vh] overflow-auto resize data-[axis=horizontal]:resize-x data-[axis=vertical]:resize-y",
  "border border-edge-control rounded-sm",
  focusRing,
  "forced-colors:border-[color:CanvasText]",
  "[&:is([data-axis=horizontal],[data-axis=both])]:data-[size=0]:w-[20rem] [&:is([data-axis=vertical],[data-axis=both])]:data-[size=0]:h-[12rem]",
  "[&:is([data-axis=horizontal],[data-axis=both])]:data-[size=1]:w-[calc(20rem+1rem)] [&:is([data-axis=vertical],[data-axis=both])]:data-[size=1]:h-[calc(12rem+1rem)]",
  "[&:is([data-axis=horizontal],[data-axis=both])]:data-[size=2]:w-[calc(20rem+2rem)] [&:is([data-axis=vertical],[data-axis=both])]:data-[size=2]:h-[calc(12rem+2rem)]",
  "[&:is([data-axis=horizontal],[data-axis=both])]:data-[size=3]:w-[calc(20rem+3rem)] [&:is([data-axis=vertical],[data-axis=both])]:data-[size=3]:h-[calc(12rem+3rem)]",
  "[&:is([data-axis=horizontal],[data-axis=both])]:data-[size=4]:w-[calc(20rem+4rem)] [&:is([data-axis=vertical],[data-axis=both])]:data-[size=4]:h-[calc(12rem+4rem)]",
  "[&:is([data-axis=horizontal],[data-axis=both])]:data-[size=5]:w-[calc(20rem+5rem)] [&:is([data-axis=vertical],[data-axis=both])]:data-[size=5]:h-[calc(12rem+5rem)]",
  "[&:is([data-axis=horizontal],[data-axis=both])]:data-[size=6]:w-[calc(20rem+6rem)] [&:is([data-axis=vertical],[data-axis=both])]:data-[size=6]:h-[calc(12rem+6rem)]",
  "[&:is([data-axis=horizontal],[data-axis=both])]:data-[size=7]:w-[calc(20rem+7rem)] [&:is([data-axis=vertical],[data-axis=both])]:data-[size=7]:h-[calc(12rem+7rem)]",
  "[&:is([data-axis=horizontal],[data-axis=both])]:data-[size=8]:w-[calc(20rem+8rem)] [&:is([data-axis=vertical],[data-axis=both])]:data-[size=8]:h-[calc(12rem+8rem)]",
  "[&:is([data-axis=horizontal],[data-axis=both])]:data-[size=9]:w-[calc(20rem+9rem)] [&:is([data-axis=vertical],[data-axis=both])]:data-[size=9]:h-[calc(12rem+9rem)]",
  "[&:is([data-axis=horizontal],[data-axis=both])]:data-[size=10]:w-[calc(20rem+10rem)] [&:is([data-axis=vertical],[data-axis=both])]:data-[size=10]:h-[calc(12rem+10rem)]",
  "[&:is([data-axis=horizontal],[data-axis=both])]:data-[size=11]:w-[calc(20rem+11rem)] [&:is([data-axis=vertical],[data-axis=both])]:data-[size=11]:h-[calc(12rem+11rem)]",
  "[&:is([data-axis=horizontal],[data-axis=both])]:data-[size=12]:w-[calc(20rem+12rem)] [&:is([data-axis=vertical],[data-axis=both])]:data-[size=12]:h-[calc(12rem+12rem)]",
].join(" ");

export const toasterClass = [
  "fixed z-[1100] grid w-[min(24rem,calc(100vw_-_2rem))] max-h-[min(70vh,32rem)] gap-[0.55rem] overflow-auto pointer-events-none",
  "data-[position=top-left]:top-[1rem] data-[position=top-left]:left-[1rem]",
  "data-[position=top-right]:top-[1rem] data-[position=top-right]:right-[1rem]",
  "data-[position=bottom-left]:bottom-[1rem] data-[position=bottom-left]:left-[1rem]",
  "data-[position=bottom-right]:right-[1rem] data-[position=bottom-right]:bottom-[1rem]",
  "data-[position=top-center]:top-[1rem] data-[position=top-center]:left-[50%] data-[position=top-center]:[transform:translateX(-50%)]",
  "data-[position=bottom-center]:bottom-[1rem] data-[position=bottom-center]:left-[50%] data-[position=bottom-center]:[transform:translateX(-50%)]",
  "[@media(max-width:36rem)]:[&[data-position^=top-]]:top-[0.5rem] [@media(max-width:36rem)]:[&[data-position^=bottom-]]:bottom-[0.5rem]",
  "[@media(max-width:36rem)]:[&[data-position$=left]]:left-[0.5rem] [@media(max-width:36rem)]:[&[data-position$=right]]:right-[0.5rem]",
].join(" ");
export const toastClass = [
  "flex items-start justify-between gap-[0.8rem] py-[0.85rem] px-[0.95rem] text-fg bg-surface",
  "border border-edge border-l-[3px] border-l-accent rounded-md [box-shadow:var(--ob-shadow-overlay)] pointer-events-auto",
  "data-[variant=success]:border-l-success data-[variant=warning]:border-l-warning data-[variant=danger]:border-l-danger",
  "forced-colors:border-[color:CanvasText]",
].join(" ");
export const toastCopyClass = "grid min-w-0 gap-[0.25rem]";
export const toastTitleClass = "text-fg text-[0.86rem] font-[650]";
export const toastDescriptionClass = "m-0 text-fg-secondary text-[0.8rem] leading-[1.4]";
export const toastCloseClass = `inline-flex items-center justify-center w-[1.8rem] h-[1.8rem] flex-[0_0_auto] text-fg-tertiary bg-transparent [border:0] rounded-sm ${inheritFont} text-[length:inherit] cursor-pointer [&:hover]:text-fg [&:hover]:bg-surface-muted ${focusRing} forced-colors:focus-visible:outline-[color:Highlight]`;

// The last row's cells and a body row under the pointer are reached by rules of primitives.css.
export const tableContainerClass = "w-full max-w-full overflow-x-auto border border-edge rounded-md forced-colors:border-[color:CanvasText]";
export const tableClass = "w-full [border-collapse:separate] [border-spacing:0] text-fg text-[0.84rem] text-left";
export const tableHeadClass = "py-[0.7rem] px-[0.8rem] text-fg-secondary bg-surface-muted border-b border-b-edge text-[0.75rem] font-[650] whitespace-nowrap forced-colors:border-[color:CanvasText]";
export const tableCellClass = "py-[0.7rem] px-[0.8rem] border-b border-b-edge align-middle forced-colors:border-[color:CanvasText]";
export const tableFooterClass = "text-fg-secondary bg-surface-muted font-[600]";
export const tableCaptionClass = "py-[0.65rem] px-[0.8rem] text-fg-tertiary text-[0.78rem] text-left caption-bottom";
