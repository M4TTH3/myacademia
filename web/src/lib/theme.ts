// A choice is saved on this device only when it differs from the system theme. theme.js applies it.

const media = window.matchMedia("(prefers-color-scheme: dark)");

export function toggleTheme() {
  const root = document.documentElement;
  const next = root.dataset.theme === "dark" ? "light" : "dark";
  try {
    if (next === (media.matches ? "dark" : "light")) localStorage.removeItem("theme");
    else localStorage.setItem("theme", next);
  } catch {
    // storage may be off, then the choice lasts until the system theme changes or the page reloads
  }
  root.dataset.theme = next;
}
