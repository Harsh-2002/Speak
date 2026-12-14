(function () {
  try {
    var stored = localStorage.getItem("asr-theme");
    var pref = stored === "light" || stored === "dark" || stored === "system" ? stored : "system";
    var dark = pref === "dark" || (pref === "system" && window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches);
    document.documentElement.dataset.theme = dark ? "dark" : "light";
    document.documentElement.dataset.themePref = pref;
    var meta = document.querySelector('meta[name="theme-color"]');
    if (meta) meta.setAttribute("content", dark ? "#0b0b0a" : "#f7f7f4");
  } catch (error) {
    document.documentElement.dataset.theme = "light";
    document.documentElement.dataset.themePref = "system";
  }
})();
