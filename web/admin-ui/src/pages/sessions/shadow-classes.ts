// The read-only Shadow observation (ShadowObservation) and its viewer (ShadowViewer), in Tailwind
// utilities on the design tokens (ADR-0166, ADR-0167, family 45): the six rules that had been written in
// the application's Tailwind entry, after the utilities, where no application rule belongs.

// The section composes after `panelClass` through `cn`: its `gap-3` replaces the panel's gap, as the
// later rule used to.
export const shadowObservationClass = "grid gap-3 my-3";
// The request form and the request's state.
export const shadowObservationStepClass = "grid gap-3";

export const shadowViewerClass = "grid gap-3 mt-3";
export const shadowViewerHeadingClass = "flex items-center justify-between gap-3 [&_h3]:m-0 [&_p]:m-0";
// The observed screen: an image, never a surface the observer can act on.
export const shadowViewerCanvasClass = "block w-full max-w-full h-auto min-h-[12rem] object-contain bg-surface-muted pointer-events-none [user-select:none]";
