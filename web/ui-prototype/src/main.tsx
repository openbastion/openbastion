import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import "./styles.css";

// Applique le choix de présentation avant le premier rendu (aucun éclair de thème).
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
