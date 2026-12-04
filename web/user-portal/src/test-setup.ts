import { afterEach } from "vitest";
import { cleanup } from "@testing-library/react";

// One clean document and clean storage per test: the theme preference lives in localStorage and on
// <html data-theme>; a leftover would make the next test pass for the wrong reason.
afterEach(() => {
  cleanup();
  window.localStorage.clear();
  window.sessionStorage.clear();
  delete document.documentElement.dataset.theme;
  delete document.documentElement.dataset.density;
});
