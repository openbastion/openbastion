// PostCSS runs one plugin: Tailwind (ADR-0166), whose theme is the design tokens'
// (@openbastion/design-tokens/tailwind.css). Vite reads this file for the build and the dev server.
export default {
  plugins: {
    "@tailwindcss/postcss": {},
  },
};
