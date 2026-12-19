# Changelog

## Unreleased

- Changed `assets/logo/{light,dark}/openbastion-symbol.svg` to the product mark, the checked
  shield on an accent tile that both applications show (ADR-0216). It replaces the reference board's
  layered shield with a padlock. The paths are unchanged; the drawing and colours are new. The
  files are copies of `web/packages/design-tokens/brand/openbastion-symbol{,-dark}.svg`.
- Added the interface utility set the reference screens use for navigation and controls,
  normalized to the library grammar (24 × 24 grid, 1.7 stroke, `currentColor`, accessible
  `aria-label`): `chevron-down`, `chevron-up`, `chevron-left`, `chevron-right`, `arrow-right`,
  `check`, `close`, `menu`, `help-circle`, `star`, `star-filled`, `filter`, `sun`, `moon`.
- Each utility icon ships its light and dark SVG asset under `assets/administration/`.

## 1.1.0

- Introduced reusable npm package structure.
- Added ESM and CommonJS builds.
- Added TypeScript declarations.
- Added CSS theme tokens.
- Added SVG asset audit.
- Added public React component exports.
