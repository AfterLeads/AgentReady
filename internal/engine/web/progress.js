(function () {
  "use strict";
  var data = JSON.parse(document.getElementById("data").textContent);
  var statuses = ["planned", "in_progress", "blocked", "done", "reviewed", "approved", "merged"];
  var text = {
    en: {
      title: "Project progress", updated: "Last activity", tasks: "Tasks by status", pending: "Waiting for you",
      blocked: "Blocked", plans: "Plans", phases: "Phases", features: "Features", recent: "Recent activity",
      when: "When", what: "What", about: "About", by: "By", nothing: "Nothing here.",
      noplan: "No plan yet. Ask your agent to plan the work.", filter: "Filter features", of: "of", tasksWord: "tasks",
      never: "no activity yet", noMatch: "No feature matches the filter.",
      branches: "Branches in flight", feature: "Feature", branch: "Branch", changed: "Files changed",
      alsoChanged: "Also changed by", nobranch: "No feature branch is in flight.", gates: "Gates", gate: "Gate",
      result: "Latest result", summary: "Summary", nogate: "No gate is configured.", notRun: "not run yet",
      rules: "Rules in effect", setting: "Setting", value: "Value",
      r: { pass: "Pass", fail: "Fail", timeout: "Timed out", error: "Error" },
      s: { planned: "Planned", in_progress: "In progress", blocked: "Blocked", done: "Done", reviewed: "Reviewed",
        approved: "Approved", merged: "Merged" },
      st: { draft: "Draft", proposed: "Proposed", active: "Active", paused: "Paused", completed: "Completed",
        cancelled: "Cancelled", superseded: "Superseded", open: "Open", rejected: "Rejected", verified: "Verified",
        integrated: "Integrated", started: "Started", ready: "Ready", closed: "Closed" }
    },
    ar: {
      title: "تقدّم المشروع", updated: "آخر نشاط", tasks: "المهام حسب الحالة", pending: "بانتظارك",
      blocked: "متوقّفة", plans: "الخطط", phases: "المراحل", features: "الميزات", recent: "النشاط الأخير",
      when: "متى", what: "ماذا", about: "بخصوص", by: "بواسطة", nothing: "لا شيء هنا.",
      noplan: "لا توجد خطة بعد. اطلب من وكيلك أن يخطط للعمل.", filter: "تصفية الميزات", of: "من", tasksWord: "مهام",
      never: "لا يوجد نشاط بعد", noMatch: "لا توجد ميزة تطابق التصفية.",
      branches: "الفروع قيد العمل", feature: "الميزة", branch: "الفرع", changed: "الملفات المتغيّرة",
      alsoChanged: "يغيّرها أيضًا", nobranch: "لا يوجد فرع ميزة قيد العمل.", gates: "البوابات", gate: "البوابة",
      result: "آخر نتيجة", summary: "الملخص", nogate: "لا توجد بوابة مُعدّة.", notRun: "لم تعمل بعد",
      rules: "القواعد السارية", setting: "الإعداد", value: "القيمة",
      r: { pass: "نجحت", fail: "فشلت", timeout: "انتهت مهلتها", error: "خطأ" },
      s: { planned: "مخطّطة", in_progress: "قيد التنفيذ", blocked: "متوقّفة", done: "منجزة", reviewed: "تمت مراجعتها",
        approved: "معتمدة", merged: "مدموجة" },
      st: { draft: "مسودة", proposed: "مقترحة", active: "نشطة", paused: "متوقفة مؤقتًا", completed: "مكتملة",
        cancelled: "ملغاة", superseded: "مستبدلة", open: "مفتوحة", rejected: "مرفوضة", verified: "تم التحقق منها",
        integrated: "مدمجة", started: "بدأت", ready: "جاهزة", closed: "مغلقة" }
    }
  };
  var key = "agentready.lang";
  var lang = text[document.documentElement.lang] ? document.documentElement.lang : "en";
  try {
    var saved = window.localStorage.getItem(key);
    if (text[saved]) { lang = saved; }
  } catch (e) { /* storage may be unavailable for files; the page still works */ }

  function el(tag, attrs, children) {
    var n = document.createElement(tag);
    Object.keys(attrs || {}).forEach(function (k) {
      if (k === "text") { n.textContent = attrs[k]; } else if (k === "style") { n.style.cssText = attrs[k]; } else { n.setAttribute(k, attrs[k]); }
    });
    (children || []).forEach(function (c) { if (c) { n.appendChild(c); } });
    return n;
  }
  function color(s) { return "--c:var(--" + s + ")"; }
  function list(section, items) {
    var box = document.getElementById(section);
    var ul = box.querySelector("ul");
    ul.textContent = "";
    items.forEach(function (x) { ul.appendChild(el("li", { text: x })); });
    box.querySelector(".none").hidden = items.length > 0;
  }
  function bar(counts, total) {
    var b = el("div", { "class": "bar", role: "img" });
    var parts = [];
    statuses.forEach(function (s) {
      var n = counts[s] || 0;
      if (!n || !total) { return; }
      b.appendChild(el("i", { style: color(s) + ";width:" + (100 * n / total) + "%", title: T().s[s] + ": " + n }));
      parts.push(T().s[s] + " " + n);
    });
    b.setAttribute("aria-label", parts.join(", ") || T().nothing);
    return b;
  }
  function rows(section, groups, empty) {
    var box = document.getElementById(section);
    var holder = box.querySelector(".rows");
    holder.textContent = "";
    groups.forEach(function (g) {
      var finished = (g.counts.approved || 0) + (g.counts.merged || 0);
      var name = el("div", { "class": "name" }, [
        el("b", { text: g.title || g.id }),
        el("span", { "class": "badge", text: statusText(g.status) }),
        el("small", {}, [el("code", { text: g.id })])
      ]);
      var right = el("div", {}, [bar(g.counts, g.total),
        el("div", { "class": "meta", text: finished + " " + T().of + " " + g.total + " " + T().tasksWord })]);
      var row = el("div", { "class": "row", "data-search": (g.id + " " + (g.title || "") + " " + g.status).toLowerCase() }, [name, right]);
      holder.appendChild(row);
    });
    var none = box.querySelector(".none");
    none.textContent = T()[empty];
    none.hidden = groups.length > 0;
  }
  function table(section, items, cells) {
    var box = document.getElementById(section);
    var tb = box.querySelector("tbody");
    tb.textContent = "";
    items.forEach(function (x) { tb.appendChild(el("tr", {}, cells(x))); });
    box.querySelector("table").hidden = !items.length;
    box.querySelector(".none").hidden = items.length > 0;
  }
  function T() { return text[lang]; }
  // statusText translates a group's status; a phase's "approved at <tag>" keeps its tag.
  function statusText(s) {
    var parts = String(s || "").split(" at ");
    var word = T().st[parts[0]] || T().s[parts[0]] || parts[0];
    return parts.length > 1 ? word + " · " + parts.slice(1).join(" at ") : word;
  }
  function fmtTime(ts) {
    if (!ts) { return ""; }
    var d = new Date(ts);
    if (isNaN(d.getTime())) { return ts; }
    try {
      return new Intl.DateTimeFormat(lang === "ar" ? "ar-EG" : "en-GB", { dateStyle: "medium", timeStyle: "short" }).format(d);
    } catch (e) { return ts; }
  }
  function applyFilter() {
    var q = document.getElementById("filter").value.trim().toLowerCase();
    var shown = 0;
    var all = document.querySelectorAll("#features .row");
    all.forEach(function (r) {
      var hit = !q || r.getAttribute("data-search").indexOf(q) >= 0;
      r.hidden = !hit;
      if (hit) { shown++; }
    });
    var none = document.querySelector("#features .none");
    if (all.length) {
      none.textContent = T().noMatch;
      none.hidden = shown > 0;
    }
  }
  function render() {
    var t = T();
    document.documentElement.lang = lang;
    document.documentElement.dir = lang === "ar" ? "rtl" : "ltr";
    document.title = t.title;
    document.querySelectorAll("[data-t]").forEach(function (n) { n.textContent = t[n.getAttribute("data-t")]; });
    document.querySelectorAll("[data-tp]").forEach(function (n) {
      n.setAttribute("placeholder", t[n.getAttribute("data-tp")]);
      n.setAttribute("aria-label", t[n.getAttribute("data-tp")]);
    });
    document.querySelectorAll(".lang button").forEach(function (b) {
      b.setAttribute("aria-pressed", String(b.getAttribute("data-lang") === lang));
    });
    var up = document.getElementById("updated");
    up.textContent = data.updated ? fmtTime(data.updated) : t.never;
    if (data.updated) { up.setAttribute("datetime", data.updated); }

    var tiles = document.getElementById("totals");
    tiles.querySelectorAll(".tile").forEach(function (n) { n.remove(); });
    statuses.forEach(function (s) {
      tiles.appendChild(el("div", { "class": "tile", style: color(s) }, [
        el("b", { text: String((data.totals || {})[s] || 0) }), el("span", { text: t.s[s] })]));
    });
    list("pending", data.pending || []);
    list("blocked", data.blocked || []);
    rows("plans", data.plans || [], "noplan");
    rows("phases", data.phases || [], "nothing");
    rows("features", data.features || [], "nothing");
    applyFilter();

    var tb = document.querySelector("#recent tbody");
    tb.textContent = "";
    (data.recent || []).forEach(function (a) {
      tb.appendChild(el("tr", {}, [
        el("td", {}, [el("time", { datetime: a.ts, text: fmtTime(a.ts) })]),
        el("td", {}, [el("code", { text: a.type })]),
        el("td", { text: a.subject }),
        el("td", {}, [el("code", { text: a.by || "" })])]));
    });
    document.querySelector("#recent table").hidden = !(data.recent || []).length;
    document.querySelector("#recent .none").hidden = (data.recent || []).length > 0;

    table("branches", data.branches || [], function (b) {
      var also = (b.overlaps || []).map(function (o) { return o.with + " (" + o.files.join(", ") + ")"; }).join("; ");
      return [el("td", {}, [el("b", { text: b.title || b.feature }), el("small", {}, [el("code", { text: " " + b.feature })])]),
        el("td", {}, [el("code", { text: b.branch })]), el("td", { text: String(b.changed) }),
        el("td", { text: also || "—" })];
    });
    table("gates", data.gates || [], function (g) {
      var res = g.result ? (t.r[g.result] || g.result) : t.notRun;
      var tone = g.result === "pass" ? "merged" : (g.result ? "blocked" : "planned");
      return [el("td", {}, [el("code", { text: g.id })]),
        el("td", {}, [el("span", { "class": "badge", style: "border-color:var(--" + tone + ")", text: res })]),
        el("td", {}, [el("time", { datetime: g.at || "", text: fmtTime(g.at) })]), el("td", { text: g.summary || "" })];
    });
    table("rules", data.rules || [], function (r) {
      return [el("td", {}, [el("code", { text: r.key })]), el("td", {}, [el("code", { text: r.value })])];
    });

    var legend = document.getElementById("legend");
    legend.textContent = "";
    statuses.forEach(function (s) { legend.appendChild(el("span", { style: color(s), text: t.s[s] })); });
  }
  document.querySelectorAll(".lang button").forEach(function (b) {
    b.addEventListener("click", function () {
      lang = b.getAttribute("data-lang");
      try { window.localStorage.setItem(key, lang); } catch (e) { /* not remembered, still switched */ }
      render();
    });
  });
  document.getElementById("filter").addEventListener("input", applyFilter);
  render();
}());
