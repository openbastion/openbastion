// @openbastion/screen (ADR-0162): the client of the Gateway's screen protocol, shared by the Admin UI
// and the User Portal. No route of its own, no token, cookie or storage, no words of its own.
export * from "./protocol";
export * from "./keys";
export { ScreenView, attachUrl, RESIZE_DEBOUNCE_MS, type ScreenDeps, type ScreenSocket, type ScreenText, type PasteOffer } from "./ScreenView";
