import React from "react";
import ReactDOM from "react-dom/client";
import App from "./App";
import "./styles.css";

// The window has no title bar of its own on macOS: leave room for its buttons.
if (navigator.userAgent.includes("Macintosh")) document.documentElement.classList.add("mac");

ReactDOM.createRoot(document.getElementById("root") as HTMLElement).render(
  <React.StrictMode>
    <App />
  </React.StrictMode>,
);
