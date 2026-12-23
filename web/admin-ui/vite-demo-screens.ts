import { join } from "node:path";
import type { Plugin } from "vite";

// ADR-0195: a production build contains no module, text or style of src/pages/mockup.

const placeholder = join(import.meta.dirname, "src/shared/demo-screens.ts");
const mockup = join(import.meta.dirname, "src/pages/mockup/");
const stylesheet = join(import.meta.dirname, "src/app/tailwind.css");
const exclusion = '@source not "../pages/mockup";';

// Off by default; an unknown value stops the build instead of being read as one or the other.
export function demoScreensEnabled(value: string | undefined): boolean {
  if (value === undefined || value === "" || value === "0") return false;
  if (value === "1") return true;
  throw new Error(`OPENBASTION_DEMO_SCREENS must be 1 or 0, not ${JSON.stringify(value)}`);
}

export function demoScreens(enabled: boolean): Plugin {
  return {
    name: "openbastion-demo-screens",
    enforce: "pre",
    load(id) {
      const file = id.split("?")[0];
      if (enabled) {
        // Re-exported rather than aliased: whatever path imports the placeholder gets the screens.
        return file === placeholder ? 'export * from "../pages/mockup/index";' : undefined;
      }
      // Whoever imports a simulated screen from production code breaks the build, whether or not
      // tree-shaking would have dropped it.
      if (file.startsWith(mockup)) throw new Error(`${file}: a simulated screen cannot be part of a production build (ADR-0195)`);
      return undefined;
    },
    transform(code, id) {
      if (!enabled || id.split("?")[0] !== stylesheet) return undefined;
      if (!code.includes(exclusion)) throw new Error(`${stylesheet}: ${exclusion} not found, the demonstration would have no style`);
      return { code: code.replace(exclusion, ""), map: null };
    },
  };
}
