import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { BrowserApp } from "./App";
import { Api } from "../shared/api";
import "@openbastion/design-tokens/foundation.css";
import "@openbastion/design-tokens/primitives.css";
import "./tailwind.css";
import "@openbastion/design-tokens/styles.css";
import "./portal.css";

// One API client for the page lifetime: the access token stays in memory and nowhere else.
const api = new Api();

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <BrowserApp api={api} />
  </StrictMode>,
);
