import { afterEach } from "vitest";
import { cleanup, configure } from "@testing-library/react";

// A loaded CI runner (or the first run after npm ci) can take more than the default second to
// render a page: the async queries wait up to 5 s. A test that waits for something that never
// comes still fails, only later.
configure({ asyncUtilTimeout: 5000 });

// One clean document and clean storage per test: the theme preference lives in localStorage and on
// <html data-theme>; a leftover would make the next test pass for the wrong reason.
afterEach(() => {
  cleanup();
  window.localStorage.clear();
  window.sessionStorage.clear();
  delete document.documentElement.dataset.theme;
  delete document.documentElement.dataset.density;
});
