// The person's colour scheme (light, dark, or absent for "follow the system"), applied before the
// page paints: a deferred script would draw the wrong scheme first and flash. app.js owns the menu.
(function () {
  "use strict";
  try {
    var theme = localStorage.getItem("update-checker-theme");
    if (theme === "light" || theme === "dark") document.documentElement.setAttribute("data-theme", theme);
  } catch (e) { /* storage refused: the system's scheme */ }
})();
