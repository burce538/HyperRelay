(function () {
  var root = document.documentElement;
  var isEn = (root.getAttribute("lang") || "").toLowerCase().indexOf("en") === 0;
  var themeBtn = document.getElementById("themeToggle");
  if (themeBtn) {
    themeBtn.addEventListener("click", function () {
      var cur = root.getAttribute("data-theme") === "light" ? "light" : "dark";
      var next = cur === "light" ? "dark" : "light";
      root.setAttribute("data-theme", next);
      try { localStorage.setItem("hyperrelay.manual.theme", next); } catch (e) {}
    });
  }

  var menuBtn = document.getElementById("menuToggle");
  var sidebar = document.getElementById("sidebar");
  if (menuBtn && sidebar) {
    menuBtn.addEventListener("click", function () {
      sidebar.classList.toggle("is-open");
    });
    sidebar.querySelectorAll("a").forEach(function (a) {
      a.addEventListener("click", function () { sidebar.classList.remove("is-open"); });
    });
  }

  // Role filter tabs
  var roleTabs = document.querySelectorAll(".role-tab");
  var navGroups = document.querySelectorAll(".nav-group");
  roleTabs.forEach(function (btn) {
    btn.addEventListener("click", function () {
      var role = btn.getAttribute("data-role");
      roleTabs.forEach(function (b) { b.classList.toggle("is-active", b === btn); });
      navGroups.forEach(function (grp) {
        var g = grp.getAttribute("data-group");
        var show = role === "all" || g === "overview" || g === role;
        grp.classList.toggle("is-hidden", !show);
      });
    });
  });

  // Copy buttons
  document.querySelectorAll("[data-copy]").forEach(function (btn) {
    btn.addEventListener("click", function () {
      var codeEl = btn.closest(".code-block").querySelector("pre code");
      if (!codeEl) return;
      var text = codeEl.textContent || "";
      if (navigator.clipboard && navigator.clipboard.writeText) {
        navigator.clipboard.writeText(text).then(function () {
          btn.textContent = isEn ? "Copied" : "已复制";
          setTimeout(function () { btn.textContent = isEn ? "Copy" : "复制"; }, 1400);
        });
      }
    });
  });

  // Image Lightbox
  var lightbox = document.getElementById("lightbox");
  var lightboxImg = document.getElementById("lightboxImg");
  var lightboxCaption = document.getElementById("lightboxCaption");
  document.querySelectorAll("img[data-zoomable]").forEach(function (img) {
    img.addEventListener("click", function () {
      lightboxImg.src = img.src;
      lightboxImg.alt = img.alt;
      lightboxCaption.textContent = img.alt || "";
      lightbox.hidden = false;
    });
  });
  document.querySelectorAll("[data-close-lightbox]").forEach(function (el) {
    el.addEventListener("click", function () { lightbox.hidden = true; });
  });

  // Client-side full-text search
  var searchModal = document.getElementById("searchModal");
  var searchTrigger = document.getElementById("searchTrigger");
  var searchInput = document.getElementById("searchInput");
  var searchResults = document.getElementById("searchResults");
  var rootPrefix = document.body.getAttribute("data-root-prefix") || "";

  function openSearch() {
    searchModal.hidden = false;
    setTimeout(function () { searchInput.focus(); }, 20);
  }
  function closeSearch() { searchModal.hidden = true; }

  if (searchTrigger) searchTrigger.addEventListener("click", openSearch);
  document.querySelectorAll("[data-close-search]").forEach(function (el) {
    el.addEventListener("click", closeSearch);
  });

  document.addEventListener("keydown", function (e) {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "k") {
      e.preventDefault();
      openSearch();
    } else if (e.key === "Escape") {
      closeSearch();
      if (lightbox) lightbox.hidden = true;
    }
  });

  function escHtml(s) {
    return String(s).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  }

  function runSearch(q) {
    var query = (q || "").trim();
    if (!query) {
      searchResults.innerHTML = isEn
        ? '<div class="search-empty">Type 1 or more keywords to search across all User Manual and Admin Manual chapters.</div>'
        : '<div class="search-empty">输入 1 个以上关键词开始全文检索（支持用户手册与管理员手册所有章节及字段）。</div>';
      return;
    }
    var data = window.__HYPERRELAY_SEARCH__ || [];
    var ql = query.toLowerCase();
    var hits = [];
    for (var i = 0; i < data.length; i++) {
      var item = data[i];
      var hay = (item.title + " " + item.headings + " " + item.text).toLowerCase();
      var pos = hay.indexOf(ql);
      if (pos !== -1) {
        var score = item.title.toLowerCase().indexOf(ql) !== -1 ? 3 : item.headings.toLowerCase().indexOf(ql) !== -1 ? 2 : 1;
        var textIdx = item.text.toLowerCase().indexOf(ql);
        var start = Math.max(0, (textIdx === -1 ? 0 : textIdx) - 36);
        var slice = item.text.slice(start, start + 110);
        if (start > 0) slice = "…" + slice;
        if (start + 110 < item.text.length) slice += "…";
        hits.push({ item: item, score: score, snippet: slice });
      }
    }
    hits.sort(function (a, b) { return b.score - a.score; });
    if (hits.length === 0) {
      searchResults.innerHTML = isEn
        ? '<div class="search-empty">No matches found for “' + escHtml(query) + '”. Try a shorter keyword.</div>'
        : '<div class="search-empty">未找到匹配「' + escHtml(query) + '」的内容，请尝试更短的关键词。</div>';
      return;
    }
    var escRe = query.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
    var rx = new RegExp("(" + escRe + ")", "ig");
    searchResults.innerHTML = hits.slice(0, 12).map(function (h) {
      var href = rootPrefix + h.item.url;
      var parts = h.snippet.split(rx);
      var snip = parts.map(function (part, pi) {
        return pi % 2 === 1 ? "<mark>" + escHtml(part) + "</mark>" : escHtml(part);
      }).join("");
      return '<a class="search-item" href="' + href + '">' +
        '<div class="search-item-head"><span>' + escHtml(h.item.title) + '</span><span class="search-item-group">' + escHtml(h.item.groupLabel) + '</span></div>' +
        '<div class="search-item-snippet">' + snip + '</div></a>';
    }).join("");
  }

  if (searchInput) {
    searchInput.addEventListener("input", function () { runSearch(searchInput.value); });
  }

  // TOC active heading spy
  var tocLinks = Array.from(document.querySelectorAll(".toc a"));
  if (tocLinks.length > 0 && "IntersectionObserver" in window) {
    var obs = new IntersectionObserver(function (entries) {
      entries.forEach(function (entry) {
        if (entry.isIntersecting) {
          var id = "#" + entry.target.id;
          tocLinks.forEach(function (a) {
            a.classList.toggle("is-current", a.getAttribute("href") === id);
          });
        }
      });
    }, { rootMargin: "-70px 0px -75% 0px" });
    document.querySelectorAll(".doc-article h2, .doc-article h3").forEach(function (h) {
      obs.observe(h);
    });
  }
})();
