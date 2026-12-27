import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { HashRouter } from "react-router";
import App from "./App";
import "./styles.css";

document.documentElement.dataset.theme = localStorage.getItem("ob-prototype-theme") === "dark" ? "dark" : "light";

createRoot(document.getElementById("root")!).render(
  <StrictMode><HashRouter ><App /></HashRouter></StrictMode>,
);
