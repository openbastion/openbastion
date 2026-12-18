// The remote screen when it fills the display (ADR-0071), in Tailwind utilities on the design tokens
// (ADR-0167, family 35): `.screen:fullscreen` and `.screen:fullscreen .screen-canvas` of styles.css,
// declaration for declaration, set on the screen's root, which keeps its `screen` class.
//
// Both stay variants of the root, at the weight of the rules they replace: (0,2,0) for the root, so
// it still wins over `.screen` (0,1,0) and its top margin; (0,3,0) for the canvas, so it still wins
// over `.screen-display-actual .screen-canvas-actual` (0,2,0) when the frame is shown at its own size.
//
// Here rather than in @openbastion/screen, which neither application scans for classes: the screen
// imports it as it imports `formActionsClass`.
export const remoteScreenFullscreenClass = [
  "[&:fullscreen]:flex [&:fullscreen]:flex-col [&:fullscreen]:justify-center [&:fullscreen]:w-[100vw] [&:fullscreen]:h-[100vh] [&:fullscreen]:box-border [&:fullscreen]:m-0 [&:fullscreen]:p-[1rem] [&:fullscreen]:[background:var(--ob-color-bg-canvas)]",
  "[&:fullscreen_.screen-canvas]:max-w-full [&:fullscreen_.screen-canvas]:max-h-[calc(100vh-7rem)] [&:fullscreen_.screen-canvas]:mx-auto",
].join(" ");
