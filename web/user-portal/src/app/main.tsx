import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./App";
import { Api } from "../shared/api";
import "@openbastion/design-tokens/styles.css";
import "./portal.css";
import "./tailwind.css";

// ONE client for the page's lifetime: the token set at login is on it, and nowhere else.
const api = new Api();

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App api={api} />
  </StrictMode>,
);
