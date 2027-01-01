import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { HashRouter } from "react-router";
import App from "./App";
import "./styles.css";

const preferences = localStorage.getItem("ob-prototype-theme");
document.documentElement.dataset.theme = preferences === "dark" ? "dark" : "light";
document.documentElement.dataset.density = localStorage.getItem("ob-prototype-density") ?? "comfortable";

createRoot(document.getElementById("root")!).render(
  <StrictMode><HashRouter ><App /></HashRouter></StrictMode>,
);
