import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./app/App.tsx";
import "./styles/app.css";
import "./styles/print.css";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);

// A printed note shows collapsed callouts open. They close again after.
let opened: HTMLDetailsElement[] = [];
window.addEventListener("beforeprint", () => {
  opened = [...document.querySelectorAll<HTMLDetailsElement>(".prose details.callout:not([open])")];
  for (const d of opened) d.open = true;
});
window.addEventListener("afterprint", () => {
  for (const d of opened) d.open = false;
  opened = [];
});
