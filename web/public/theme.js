// Sets the theme before the first paint: the choice saved on this device, else the system's,
// followed as the system changes.
(function () {
  var media = matchMedia("(prefers-color-scheme: dark)");
  function apply() {
    var t = null;
    try {
      t = localStorage.getItem("theme");
    } catch (e) {}
    document.documentElement.dataset.theme = t === "light" || t === "dark" ? t : media.matches ? "dark" : "light";
  }
  apply();
  media.addEventListener("change", apply);
})();
