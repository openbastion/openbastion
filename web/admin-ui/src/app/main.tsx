import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import { Api } from "../shared/api";
import { readOperatorPreferences } from "../shared/operatorPreferences";
import "@openbastion/design-tokens/foundation.css";
import "@openbastion/design-tokens/primitives.css";
import "./tailwind.css";
import "@openbastion/design-tokens/styles.css";

// Apply non-sensitive presentation preferences before the first React render to avoid a theme flash.
const initialPreferences = readOperatorPreferences();
const prefersDark = window.matchMedia?.("(prefers-color-scheme: dark)").matches ?? false;
document.documentElement.dataset.theme = initialPreferences.theme === "system"
  ? prefersDark ? "dark" : "light"
  : initialPreferences.theme;
document.documentElement.dataset.density = initialPreferences.density;

// ONE client for the page's lifetime. App's `api = new Api()` default only applies when no prop
// is passed, and it is evaluated on every render: the token set at login landed on an instance
// the next render had already replaced, so every call after signing in went out unauthenticated.
const api = new Api();

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App api={api} />
  </StrictMode>,
);
