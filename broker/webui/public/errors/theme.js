// Error pages: follow the system's light or dark mode, as the web UI does.
document.documentElement.dataset.theme = matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
