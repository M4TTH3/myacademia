import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { App } from "./app/App.tsx";
import { watchPrinting } from "./lib/print.ts";
import { watchScrollbars } from "./lib/scrollbars.ts";
import "./styles/app.css";
import "./styles/print.css";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <App />
  </StrictMode>,
);

watchPrinting();
watchScrollbars();
