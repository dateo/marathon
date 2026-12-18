import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import App from "./App.jsx";
import { listenForNotificationTaps } from "./lib/webpush.js";
import "./index.css";

listenForNotificationTaps();
createRoot(document.getElementById("root")).render(<StrictMode><App /></StrictMode>);
