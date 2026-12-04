/* =============================================================================
   effects.js — theme controller (archival paper default), copy, tabs, TOC spy
   ============================================================================= */
(function () {
  "use strict";

  const THEME_KEY = "javajive:theme";
  const root = document.documentElement;

  function getSystem() {
    return (window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches)
      ? "dark"
      : "light";
  }

  function applyTheme(pref) {
    const effective = pref === "system" ? getSystem() : pref;
    root.setAttribute("data-theme", effective);
    root.setAttribute("data-theme-pref", pref);
    const btn = document.getElementById("theme-toggle");
    if (btn) {
      const labels = {
        light: "Theme: archival paper (light)",
        dark: "Theme: archival obsidian (dark)",
        system: "Theme: follow system"
      };
      btn.title = labels[pref] || labels.light;
      btn.setAttribute("aria-label", labels[pref] || labels.light);
    }
  }

  function getStored() {
    try {
      // Archival light paper is default for publication aesthetics.
      return localStorage.getItem(THEME_KEY) || "light";
    } catch (e) {
      return "light";
    }
  }

  function setStored(v) {
    try { localStorage.setItem(THEME_KEY, v); } catch (e) {}
  }

  function cycle() {
    const cur = getStored();
    const next = cur === "light" ? "dark" : cur === "dark" ? "system" : "light";
    setStored(next);
    applyTheme(next);
    showToast("theme: " + next);
    return next;
  }

  // Toast feedback
  let toastTimer = null;
  function showToast(msg) {
    const t = document.getElementById("toast");
    if (!t) return;
    t.textContent = msg;
    t.classList.add("toast-show");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () { t.classList.remove("toast-show"); }, 1500);
  }

  // Clipboard copy
  function copyText(text) {
    if (!text) return Promise.resolve(false);
    if (navigator.clipboard && navigator.clipboard.writeText) {
      return navigator.clipboard.writeText(text).then(function () { return true; }).catch(function () { return fallbackCopy(text); });
    }
    return Promise.resolve(fallbackCopy(text));
  }

  function fallbackCopy(text) {
    try {
      const ta = document.createElement("textarea");
      ta.value = text;
      ta.setAttribute("readonly", "");
      ta.style.position = "absolute";
      ta.style.left = "-9999px";
      document.body.appendChild(ta);
      ta.select();
      const ok = document.execCommand("copy");
      document.body.removeChild(ta);
      return ok;
    } catch (e) {
      return false;
    }
  }

  function bindGlobalCopy() {
    document.addEventListener("click", function (e) {
      const btn = e.target.closest("[data-copy-target], [data-copy-text]");
      if (!btn) return;
      e.preventDefault();
      let text = btn.dataset.copyText;
      if (!text) {
        const sel = btn.dataset.copyTarget;
        const node = sel ? document.querySelector(sel) : null;
        if (node) text = node.innerText || node.textContent || "";
      }
      if (!text) return;
      copyText(text.trim()).then(function (ok) {
        if (ok) {
          btn.setAttribute("data-copied", "1");
          setTimeout(function () { btn.removeAttribute("data-copied"); }, 1200);
          showToast(document.documentElement.getAttribute("data-lang") === "zh" ? "已复制到剪贴板" : "Copied to clipboard");
        } else {
          showToast("copy failed");
        }
      });
    });
  }

  // Generic workbench tab groups
  function bindTabs() {
    document.querySelectorAll("[data-tab-group]").forEach(function (group) {
      const tabs = group.querySelectorAll("[role='tab']");
      const panels = group.querySelectorAll("[role='tabpanel']");
      tabs.forEach(function (tab) {
        tab.addEventListener("click", function () {
          const target = tab.getAttribute("data-tab");
          tabs.forEach(function (t) { t.setAttribute("aria-selected", String(t === tab)); });
          panels.forEach(function (p) {
            if (p.getAttribute("data-panel") === target) p.removeAttribute("hidden");
            else p.setAttribute("hidden", "");
          });
        });
      });
    });
  }

  // Sticky TOC scroll-spy
  function bindTocSpy() {
    const links = Array.from(document.querySelectorAll(".toc-list a[href^='#']"));
    if (!links.length) return;
    const sections = links.map(function (a) {
      const id = a.getAttribute("href").slice(1);
      return { link: a, el: document.getElementById(id) };
    }).filter(function (x) { return Boolean(x.el); });

    function update() {
      const y = window.scrollY + 120;
      let current = sections[0];
      for (const s of sections) {
        if (s.el.offsetTop <= y) current = s;
      }
      links.forEach(function (a) { a.classList.remove("active"); });
      if (current) current.link.classList.add("active");
    }

    window.addEventListener("scroll", update, { passive: true });
    update();
  }

  applyTheme(getStored());

  if (window.matchMedia) {
    const mql = window.matchMedia("(prefers-color-scheme: dark)");
    const onChange = function () {
      if (getStored() === "system") applyTheme("system");
    };
    if (mql.addEventListener) mql.addEventListener("change", onChange);
    else if (mql.addListener) mql.addListener(onChange);
  }

  document.addEventListener("DOMContentLoaded", function () {
    const btn = document.getElementById("theme-toggle");
    if (btn) btn.addEventListener("click", cycle);
    bindGlobalCopy();
    bindTabs();
    bindTocSpy();
    const y = document.getElementById("foot-year");
    if (y) y.textContent = String(new Date().getFullYear());
  });

  window.JavaJiveFx = {
    showToast: showToast,
    copyText: copyText,
    cycleTheme: cycle,
    getTheme: getStored,
    applyTheme: function (pref) {
      setStored(pref);
      applyTheme(pref);
    }
  };
})();
