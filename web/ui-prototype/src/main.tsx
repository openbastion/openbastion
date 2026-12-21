import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import "@openbastion/design-tokens/foundation.css";
import "@openbastion/design-tokens/primitives.css";
import "./styles.css";
import "@openbastion/design-tokens/styles.css";

// Apply the presentation choice before the first render, as the Admin UI does (no theme flash).
const storedTheme = window.localStorage.getItem("ob-prototype-theme");
const prefersDark = window.matchMedia?.("(prefers-color-scheme: dark)").matches ?? false;
document.documentElement.dataset.theme =
  storedTheme === "dark" || storedTheme === "light" ? storedTheme : prefersDark ? "dark" : "light";
document.documentElement.dataset.density =
  window.localStorage.getItem("ob-prototype-density") === "compact" ? "compact" : "comfortable";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);
