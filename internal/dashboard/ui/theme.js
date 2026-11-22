// The person's display choices, applied before the page paints: the colour
// scheme (light, dark, or absent for "follow the system") and whether the
// drawer is collapsed to a rail of icons.
//
// It is the one script loaded without defer, because a deferred one would draw
// the page in the wrong scheme first and then flash. It reads localStorage and
// sets two attributes on <html>; app.css does the rest. The menu that changes
// these choices is app.js's.
(function () {
  "use strict";
  var root = document.documentElement;
  try {
    var theme = localStorage.getItem("update-checker-theme");
    if (theme === "light" || theme === "dark") root.setAttribute("data-theme", theme);
    if (localStorage.getItem("update-checker-rail") === "mini") root.setAttribute("data-rail", "mini");
  } catch (e) { /* storage refused: the system's scheme and a full drawer */ }
})();
