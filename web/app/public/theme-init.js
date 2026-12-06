// SPDX-License-Identifier: AGPL-3.0-only
// Applies the saved colour theme before the first paint, so the page does not
// flash light before switching to dark. Kept out of index.html because the
// Content-Security-Policy forbids inline scripts.
try {
  const theme = localStorage.getItem("ik-theme");
  if (theme === "light" || theme === "dark") document.documentElement.dataset.theme = theme;
} catch {}
