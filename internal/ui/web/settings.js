(function () {
  "use strict";
  var boot = JSON.parse(document.getElementById("boot").textContent);
  var text = {
    en: {
      title: "AgentReady settings", file: "Settings file:", overview: "Overview", discard: "Discard changes",
      review: "Review and save", save: "Save", cancel: "Cancel", close: "Close", reload: "Reload the page",
      on: "On", off: "Off", none: "(none)", def: "Default:", reset: "Use the default", guards: "protection",
      guardsTip: "Loosening this needs a person to type a code in the terminal.",
      changed: "changed", onePerLine: "One per line.", add: "Add", remove: "Remove", entry: "Entry",
      checking: "Checking…", nChanges: "{n} unsaved changes", oneChange: "1 unsaved change",
      nWeaken: "{n} loosen protection", noChanges: "No changes yet.", problem: "Problem:",
      reviewTitle: "Save these changes?", reviewIntro: "AgentReady checked the new settings. This is what changes:",
      weakTitle: "These changes loosen protection",
      weakIntro: "After you press Save, go to the terminal where 'agentready ui' runs and type the code it shows. An agent cannot do this step.",
      waitTitle: "Type the code in the terminal",
      waitIntro: "Go to the terminal window where 'agentready ui' runs. It shows a four-letter code: type it there and press Enter. Press Enter alone to cancel.",
      waiting: "Waiting for the code…", saved: "Saved. AgentReady uses the new settings now.",
      undone: "Done: the earlier settings are back.", failedTitle: "Not saved",
      overviewIntro: "Change any setting from these pages. Nothing is written until you press Review and save, and every save can be undone.",
      where: "Where your settings live",
      whereText: "AgentReady keeps its settings in this file inside your project. The page writes it there for you; you never need to move or edit it by hand.",
      setupTitle: "AgentReady is not set up in this folder yet",
      setupText: "Set it up here: AgentReady finds your build, lint and test commands, writes its settings file and connects to your project. Nothing in your own files changes.",
      setup: "Set up AgentReady here", setupDone: "AgentReady is set up. Check the commands it found below.",
      brokenTitle: "The settings file has a problem",
      brokenText: "The page shows the default settings instead. Saving writes a correct file in its place, and Undo can put the old one back.",
      confirmTitle: "{n} checks were found automatically",
      confirmText: "AgentReady guessed these commands from your project. Look at each one in Checks. When it is right, press Looks right, then save.",
      acceptAll: "They all look right", acceptOne: "Looks right", foundBadge: "found automatically: check it",
      detectedTitle: "More checks found in your project", addThis: "Add",
      openChecks: "Open Checks", status: "Right now", profileIs: "Profile", checksAre: "Checks",
      savesTitle: "Recent saves", undo: "Undo", undoneBy: "undone", noSaves: "No saves yet.",
      noTerminal: "Changes that loosen protection cannot be confirmed from this terminal",
      closeTitle: "When you are done", closeText: "Close the settings to stop the page. Unsaved changes are lost.",
      closeBtn: "Close settings", closed: "The settings are closed. You can close this tab.",
      addCheck: "Add a check", checkName: "Name", command: "Command", when: "Must pass:", details: "More settings",
      noGates: "No checks yet. Add one, or add a check AgentReady found in your project.",
      unsavedFirst: "Save or discard your changes first.", install: "Install", update: "Update", installed: "installed",
      options: "Options:", removeTool: "Remove", toolDone: "Done.", presetSet: "The profile also set {n} settings to its own values.",
      unknownErr: "Something went wrong. Reload the page and try again.", leave: "You have unsaved changes.",
      conflictNote: "Reload the page to see the file as it is now.", gateKey: "check {id}", newGate: "new check",
      lazyTitle: "Lazy mode", lazyIntro: "Lazy mode merges into each phase's branch for you within the mandate you approved, and asks you only when it should. Run the commands below in your terminal.",
      mandate: "Mandate", mandateActive: "holds", mandateNone: "none yet", mandateRevoked: "revoked", mandateVoid: "no longer holds",
      inboxTitle: "Waiting on you", inboxNone: "Nothing waits on you.", blocks: "the run waits for this",
      mergedTitle: "Merged for you since your last look", mergedOf: "{n} of at most", lookFirst: "look at this first",
      trustTitle: "Trust earned per area", why: "Why:"
    },
    ar: {
      title: "إعدادات AgentReady", file: "ملف الإعدادات:", overview: "نظرة عامة", discard: "تجاهل التغييرات",
      review: "مراجعة وحفظ", save: "حفظ", cancel: "إلغاء", close: "إغلاق", reload: "إعادة تحميل الصفحة",
      on: "مفعّل", off: "متوقف", none: "(لا شيء)", def: "الافتراضي:", reset: "استعمال الافتراضي", guards: "حماية",
      guardsTip: "تخفيف هذا الإعداد يحتاج إلى شخص يكتب رمزًا في الطرفية.",
      changed: "تغيّر", onePerLine: "عنصر في كل سطر.", add: "إضافة", remove: "حذف", entry: "إدخال",
      checking: "جارٍ الفحص…", nChanges: "{n} تغييرات غير محفوظة", oneChange: "تغيير واحد غير محفوظ",
      nWeaken: "{n} منها تخفف الحماية", noChanges: "لا تغييرات بعد.", problem: "مشكلة:",
      reviewTitle: "حفظ هذه التغييرات؟", reviewIntro: "فحص AgentReady الإعدادات الجديدة. هذا ما يتغيّر:",
      weakTitle: "هذه التغييرات تخفف الحماية",
      weakIntro: "بعد الضغط على حفظ، اذهب إلى الطرفية التي يعمل فيها 'agentready ui' واكتب الرمز الذي تعرضه. لا يستطيع وكيل القيام بهذه الخطوة.",
      waitTitle: "اكتب الرمز في الطرفية",
      waitIntro: "اذهب إلى نافذة الطرفية التي يعمل فيها 'agentready ui'. تعرض رمزًا من أربعة أحرف: اكتبه هناك واضغط Enter. اضغط Enter وحده للإلغاء.",
      waiting: "بانتظار الرمز…", saved: "تم الحفظ. يستعمل AgentReady الإعدادات الجديدة الآن.",
      undone: "تم: عادت الإعدادات السابقة.", failedTitle: "لم يُحفظ",
      overviewIntro: "غيّر أي إعداد من هذه الصفحات. لا يُكتب شيء حتى تضغط مراجعة وحفظ، وكل حفظ يمكن التراجع عنه.",
      where: "أين تُحفظ إعداداتك",
      whereText: "يحفظ AgentReady إعداداته في هذا الملف داخل مشروعك. تكتبه الصفحة هناك نيابة عنك، فلا حاجة إلى نقله أو تعديله يدويًا.",
      setupTitle: "AgentReady غير مُعدّ في هذا المجلد بعد",
      setupText: "أعدّه هنا: يكتشف AgentReady أوامر البناء والتدقيق والاختبار، ويكتب ملف إعداداته، ويرتبط بمشروعك. لا يتغيّر شيء في ملفاتك.",
      setup: "إعداد AgentReady هنا", setupDone: "تم إعداد AgentReady. راجع الأوامر التي اكتشفها أدناه.",
      brokenTitle: "في ملف الإعدادات مشكلة",
      brokenText: "تعرض الصفحة الإعدادات الافتراضية بدلًا منه. الحفظ يكتب ملفًا صحيحًا مكانه، ويستطيع التراجع إعادة الملف القديم.",
      confirmTitle: "اكتُشف {n} من الفحوص تلقائيًا",
      confirmText: "خمّن AgentReady هذه الأوامر من مشروعك. راجع كلًّا منها في الفحوص. إن كان صحيحًا فاضغط يبدو صحيحًا، ثم احفظ.",
      acceptAll: "كلها تبدو صحيحة", acceptOne: "يبدو صحيحًا", foundBadge: "اكتُشف تلقائيًا: راجعه",
      detectedTitle: "فحوص أخرى وُجدت في مشروعك", addThis: "إضافة",
      openChecks: "فتح الفحوص", status: "الآن", profileIs: "الوضع", checksAre: "الفحوص",
      savesTitle: "عمليات الحفظ الأخيرة", undo: "تراجع", undoneBy: "تم التراجع عنه", noSaves: "لا عمليات حفظ بعد.",
      noTerminal: "لا يمكن تأكيد التغييرات التي تخفف الحماية من هذه الطرفية",
      closeTitle: "عند الانتهاء", closeText: "أغلق الإعدادات لإيقاف الصفحة. التغييرات غير المحفوظة تضيع.",
      closeBtn: "إغلاق الإعدادات", closed: "أُغلقت الإعدادات. يمكنك إغلاق هذا التبويب.",
      addCheck: "إضافة فحص", checkName: "الاسم", command: "الأمر", when: "يجب أن ينجح:", details: "إعدادات أخرى",
      noGates: "لا فحوص بعد. أضف فحصًا، أو أضف فحصًا وجده AgentReady في مشروعك.",
      unsavedFirst: "احفظ تغييراتك أو تجاهلها أولًا.", install: "تثبيت", update: "تحديث", installed: "مثبّت",
      options: "خيارات:", removeTool: "إزالة", toolDone: "تم.", presetSet: "ضبط الوضع أيضًا {n} من الإعدادات على قيمه الخاصة.",
      unknownErr: "حدث خطأ. أعد تحميل الصفحة وحاول مرة أخرى.", leave: "لديك تغييرات غير محفوظة.",
      conflictNote: "أعد تحميل الصفحة لترى الملف كما هو الآن.", gateKey: "الفحص {id}", newGate: "فحص جديد",
      lazyTitle: "الوضع الكسول", lazyIntro: "يدمج الوضع الكسول في فرع كل مرحلة نيابة عنك ضمن التفويض الذي وافقت عليه، ولا يسألك إلا حين يجب. شغّل الأوامر أدناه في الطرفية.",
      mandate: "التفويض", mandateActive: "سارٍ", mandateNone: "لا يوجد بعد", mandateRevoked: "مسحوب", mandateVoid: "لم يعد ساريًا",
      inboxTitle: "بانتظارك", inboxNone: "لا شيء بانتظارك.", blocks: "التشغيل ينتظر هذا",
      mergedTitle: "ما دُمج نيابة عنك منذ آخر مراجعة", mergedOf: "{n} من أصل", lookFirst: "راجع هذا أولًا",
      trustTitle: "الثقة المكتسبة في كل مجال", why: "السبب:"
    }
  };
  var storeKey = "agentready.lang";
  var lang = text[boot.lang] ? boot.lang : "en";
  try {
    var saved = window.localStorage.getItem(storeKey);
    if (text[saved]) { lang = saved; }
  } catch (e) { /* storage may be unavailable; the page still works */ }
  if (window.history && window.history.replaceState) { window.history.replaceState(null, "", "/"); }

  var state = null, orig = null, cur = null, section = "overview", timer = null, last = null, closed = false;
  var fields = {};
  boot.sections.forEach(function (s) { s.fields.forEach(function (f) { fields[f.key] = f; }); });

  function t(k, n) { var s = text[lang][k] || text.en[k] || k; return n === undefined ? s : s.replace("{n}", n); }
  function tx(o) { return (o && (o[lang] || o.en)) || ""; }
  function el(tag, attrs, kids) {
    var node = document.createElement(tag);
    Object.keys(attrs || {}).forEach(function (k) {
      var v = attrs[k];
      if (v === undefined || v === null || v === false) { return; }
      if (k === "text") { node.textContent = v; } else if (k.indexOf("on") === 0) { node.addEventListener(k.slice(2), v); } else { node.setAttribute(k, v === true ? "" : v); }
    });
    (kids || []).forEach(function (c) { if (c) { node.appendChild(typeof c === "string" ? document.createTextNode(c) : c); } });
    return node;
  }
  function clone(o) { return JSON.parse(JSON.stringify(o)); }
  function same(a, b) { return JSON.stringify(a) === JSON.stringify(b); }
  function get(o, path) {
    return path.split(".").reduce(function (v, p) { return v === undefined || v === null ? undefined : v[p]; }, o);
  }
  function set(o, path, v) {
    var parts = path.split("."), last = parts.pop();
    parts.forEach(function (p) { if (o[p] === undefined || o[p] === null || typeof o[p] !== "object") { o[p] = {}; } o = o[p]; });
    o[last] = v;
  }

  function api(method, path, body) {
    var opt = { method: method, cache: "no-store", credentials: "same-origin",
      headers: { "X-AgentReady-Token": boot.token, "Content-Type": "application/json" } };
    if (body !== undefined) { opt.body = JSON.stringify(body); }
    return window.fetch(path, opt).then(function (r) {
      return r.json().then(function (d) { return { status: r.status, data: d }; }, function () { return { status: r.status, data: {} }; });
    }, function () { return { status: 0, data: {} }; });
  }
  function errOf(res) {
    var e = res && res.data && res.data.error;
    if (e && (e[lang] || e.en)) { return e[lang] || e.en; }
    return { what: t("unknownErr"), why: "", "do": "" };
  }
  function errNode(e, cls) {
    return el("div", { "class": "note bad" + (cls ? " " + cls : "") }, [
      el("p", {}, [el("b", { text: e.what })]), e.why ? el("p", { text: e.why }) : null, e["do"] ? el("p", { text: e["do"] }) : null]);
  }

  // ---- language ----
  function applyLang() {
    document.documentElement.lang = lang;
    document.documentElement.dir = lang === "ar" ? "rtl" : "ltr";
    document.title = t("title");
    Array.prototype.forEach.call(document.querySelectorAll("[data-t]"), function (n) { n.textContent = t(n.getAttribute("data-t")); });
    Array.prototype.forEach.call(document.querySelectorAll(".lang button"), function (b) {
      b.setAttribute("aria-pressed", String(b.getAttribute("data-lang") === lang));
    });
  }
  Array.prototype.forEach.call(document.querySelectorAll(".lang button"), function (b) {
    b.addEventListener("click", function () {
      lang = b.getAttribute("data-lang");
      try { window.localStorage.setItem(storeKey, lang); } catch (e) { /* ignore */ }
      applyLang(); render();
    });
  });

  // ---- values ----
  function defaultOf(key) {
    var preset = state.presets && state.presets[cur.profile];
    if (preset && Object.prototype.hasOwnProperty.call(preset, key)) { return preset[key]; }
    return get(state.defaults, key);
  }
  function show(v) {
    if (v === undefined || v === null || v === "") { return t("none"); }
    if (v === true) { return t("on"); }
    if (v === false) { return t("off"); }
    if (Array.isArray(v)) {
      if (!v.length) { return t("none"); }
      return v.map(function (x) { return typeof x === "object" ? show(x) : String(x); }).join(", ");
    }
    if (typeof v === "object") {
      if (v.run !== undefined) { return v.id + ": " + v.run; }
      return Object.keys(v).filter(function (k) { return v[k] !== "" && v[k] !== null && !(Array.isArray(v[k]) && !v[k].length); })
        .map(function (k) { return k + "=" + show(v[k]); }).join("; ");
    }
    return String(v);
  }
  function dirty() { return cur && orig && !same(cur, orig); }
  function changedKeys(sec) {
    var n = 0;
    sec.fields.forEach(function (f) {
      var keys = f.covers && f.covers.length ? f.covers : [f.key];
      if (f.kind === "adapters") { return; }
      keys.forEach(function (k) { if (!same(get(cur, k), get(orig, k))) { n++; } });
    });
    return n;
  }

  // ---- controls ----
  function control(f, value, onChange, idBase) {
    var id = idBase || ("f-" + f.key.replace(/[^a-z0-9]/gi, "-"));
    switch (f.kind) {
      case "bool": {
        var box = el("input", { type: "checkbox", id: id });
        box.checked = !!value;
        var word = el("span", { text: value ? t("on") : t("off") });
        box.addEventListener("change", function () { word.textContent = box.checked ? t("on") : t("off"); onChange(box.checked); });
        return el("label", { "class": "toggle" }, [box, word]);
      }
      case "int": {
        var num = el("input", { type: "number", id: id, step: "1", min: f.min, max: f.max, inputmode: "numeric", "class": "ltr" });
        num.value = value === undefined || value === null ? "" : String(value);
        num.addEventListener("input", function () { var v = parseInt(num.value, 10); onChange(isNaN(v) ? 0 : v); });
        return num;
      }
      case "choice": {
        var sel = el("select", { id: id });
        var known = false;
        (f.choices || []).forEach(function (c) {
          var o = el("option", { value: c.value, text: tx(c.label) });
          if (c.value === (value || "")) { o.selected = true; known = true; }
          sel.appendChild(o);
        });
        if (!known && value) { var o = el("option", { value: value, text: value }); o.selected = true; sel.appendChild(o); }
        sel.addEventListener("change", function () { onChange(sel.value); });
        return sel;
      }
      case "multi": {
        var have = Array.isArray(value) ? value.slice() : [];
        var wrap = el("div", { "class": "checks", role: "group", id: id });
        var values = (f.choices || []).map(function (c) { return c.value; });
        have.forEach(function (v) { if (values.indexOf(v) < 0) { values.push(v); } });
        var boxes = [];
        values.forEach(function (v) {
          var c = (f.choices || []).filter(function (x) { return x.value === v; })[0];
          var cb = el("input", { type: "checkbox", value: v });
          cb.checked = have.indexOf(v) >= 0;
          boxes.push(cb);
          cb.addEventListener("change", function () {
            onChange(boxes.filter(function (b) { return b.checked; }).map(function (b) { return b.value; }));
          });
          wrap.appendChild(el("label", {}, [cb, el("span", { text: c ? tx(c.label) : v })]));
        });
        return wrap;
      }
      case "list": {
        var ta = el("textarea", { id: id, "class": "ltr", rows: String(Math.min(8, Math.max(2, (value || []).length + 1))), spellcheck: "false" });
        ta.value = (value || []).join("\n");
        ta.addEventListener("input", function () {
          onChange(ta.value.split("\n").map(function (s) { return s.trim(); }).filter(function (s) { return s !== ""; }));
        });
        return ta;
      }
      case "objects":
        return objects(f, value || [], onChange, id);
      default: {
        var inp = el("input", { type: "text", id: id, dir: f.kind === "regex" ? "ltr" : "auto", spellcheck: "false",
          "class": f.kind === "regex" ? "ltr" : "" });
        inp.value = value === undefined || value === null ? "" : String(value);
        inp.addEventListener("input", function () { onChange(inp.value); });
        return inp;
      }
    }
  }
  function blank(sub) {
    var o = {};
    sub.forEach(function (s) { o[s.key] = s.kind === "list" ? [] : s.kind === "int" ? 0 : s.kind === "bool" ? false : (s.kind === "choice" && s.choices && s.choices[0] ? s.choices[0].value : ""); });
    return o;
  }
  function objects(f, list, onChange, id) {
    var wrap = el("div", { id: id });
    function draw() {
      wrap.textContent = "";
      list.forEach(function (item, i) {
        var box = el("div", { "class": "entry" });
        f.sub.forEach(function (s) {
          var cid = id + "-" + i + "-" + s.key;
          box.appendChild(el("div", { "class": "row" }, [el("label", { "for": cid, text: tx(s.label), title: tx(s.help) }),
            control(s, item[s.key], function (v) { item[s.key] = v; onChange(list); }, cid)]));
        });
        box.appendChild(el("div", {}, [el("button", { type: "button", "class": "small", text: t("remove"),
          onclick: function () { list.splice(i, 1); onChange(list); draw(); } })]));
        wrap.appendChild(box);
      });
      wrap.appendChild(el("button", { type: "button", "class": "small", text: t("add"),
        onclick: function () { list.push(blank(f.sub)); onChange(list); draw(); } }));
    }
    draw();
    return wrap;
  }

  function fieldRow(f) {
    var value = get(cur, f.key);
    var row = el("div", { "class": "field" + (same(value, get(orig, f.key)) ? "" : " changed") });
    var id = "f-" + f.key.replace(/[^a-z0-9]/gi, "-");
    var label = el("div", { "class": "label" }, [
      el("label", { "for": id }, [el("b", { text: tx(f.label) })]),
      f.guards ? el("span", { "class": "badge guard", title: t("guardsTip"), text: t("guards") }) : null,
      same(value, get(orig, f.key)) ? null : el("span", { "class": "badge new", text: t("changed") }),
      el("span", { "class": "help", text: tx(f.help) }),
      el("span", { "class": "key", text: f.key })]);
    var ctl = control(f, value, function (v) {
      set(cur, f.key, v);
      if (f.key === "profile") { applyPreset(v); }
      row.className = "field" + (same(get(cur, f.key), get(orig, f.key)) ? "" : " changed");
      changed();
    });
    row.appendChild(label);
    row.appendChild(el("div", {}, [ctl, f.kind === "list" ? el("span", { "class": "help", text: t("onePerLine") }) : null]));
    var d = defaultOf(f.key);
    if (f.kind !== "objects" && d !== undefined) {
      var meta = el("div", { "class": "meta" }, [el("span", { text: t("def") + " " + show(d) })]);
      if (!same(d, value)) {
        meta.appendChild(el("button", { type: "button", "class": "link", text: t("reset"), onclick: function () {
          set(cur, f.key, clone(d)); changed(); render();
        } }));
      }
      row.appendChild(meta);
    }
    return row;
  }
  function applyPreset(profile) {
    var preset = state.presets && state.presets[profile];
    if (!preset) { return; }
    var n = 0;
    Object.keys(preset).forEach(function (k) { if (!same(get(cur, k), preset[k])) { set(cur, k, clone(preset[k])); n++; } });
    if (n) { toast(t("presetSet", n)); render(); }
  }

  // ---- checks (gates) ----
  function profiles() { if (!cur.gate_profiles) { cur.gate_profiles = {}; } return cur.gate_profiles; }
  function inProfile(p, id) { var l = profiles()[p] || []; return l.indexOf(id) >= 0; }
  function setProfile(p, id, on) {
    var l = (profiles()[p] || []).filter(function (x) { return x !== id; });
    if (on) { l.push(id); }
    profiles()[p] = l;
  }
  function renameGate(from, to) {
    boot.gate_profiles.forEach(function (p) {
      profiles()[p.value] = (profiles()[p.value] || []).map(function (x) { return x === from ? to : x; });
    });
  }
  function dropGate(id) { boot.gate_profiles.forEach(function (p) { setProfile(p.value, id, false); }); }
  function newGate(g) {
    return { id: g.id || "", run: g.run || "", tags: g.tags || [], timeout_seconds: g.timeout_seconds || 600, parser: g.parser || "none",
      report: g.report || "", env: g.env || {}, isolated: !!g.isolated, environment: g.environment || "",
      coverage: g.coverage || { format: "", report: "", min: 0, ratchet: false } };
  }
  function gateCard(g, i, draw) {
    var card = el("div", { "class": "gate" + (g.confirm ? " unconfirmed" : "") });
    var idIn = el("input", { type: "text", "class": "ltr", value: g.id, "aria-label": t("checkName"), spellcheck: "false" });
    var runIn = el("input", { type: "text", "class": "ltr", value: g.run, "aria-label": t("command"), spellcheck: "false" });
    idIn.addEventListener("input", function () { var old = g.id; g.id = idIn.value.trim(); renameGate(old, g.id); changed(); });
    runIn.addEventListener("input", function () { g.run = runIn.value; changed(); });
    card.appendChild(el("div", { "class": "top" }, [
      el("div", {}, [el("label", { text: t("checkName") }), idIn]),
      el("div", {}, [el("label", { text: t("command") }), runIn]),
      el("button", { type: "button", "class": "danger", text: t("remove"), onclick: function () {
        dropGate(g.id); cur.gates.splice(i, 1); changed(); draw();
      } })]));
    if (g.confirm) {
      card.appendChild(el("div", {}, [el("span", { "class": "badge guard", text: t("foundBadge") }), " ",
        el("button", { type: "button", "class": "small", text: t("acceptOne"), onclick: function () { delete g.confirm; changed(); draw(); } })]));
    }
    var when = el("div", { "class": "when" }, [el("span", { text: t("when") })]);
    boot.gate_profiles.forEach(function (p) {
      var cb = el("input", { type: "checkbox" });
      cb.checked = inProfile(p.value, g.id);
      cb.addEventListener("change", function () { setProfile(p.value, g.id, cb.checked); changed(); });
      when.appendChild(el("label", {}, [cb, el("span", { text: tx(p.label) })]));
    });
    card.appendChild(when);
    var more = el("div", { "class": "entry" });
    boot.gate_fields.forEach(function (f) {
      if (f.key === "id" || f.key === "run") { return; }
      var cid = "g-" + i + "-" + f.key.replace(/\./g, "-");
      var v = get(g, f.key);
      if (f.key === "env") { v = Object.keys(g.env || {}).sort().map(function (k) { return k + "=" + g.env[k]; }); }
      more.appendChild(el("div", { "class": "row" }, [el("label", { "for": cid, text: tx(f.label), title: tx(f.help) }),
        control(f, v, function (nv) {
          if (f.key === "env") {
            var m = {};
            nv.forEach(function (line) { var at = line.indexOf("="); if (at > 0) { m[line.slice(0, at).trim()] = line.slice(at + 1); } });
            g.env = m;
          } else if ((f.key === "paths" || f.key === "inputs") && !nv.length) {
            delete g[f.key];
          } else { set(g, f.key, nv); }
          changed();
        }, cid)]));
    });
    card.appendChild(el("details", {}, [el("summary", { text: t("details") }), more]));
    return card;
  }
  function gatesEditor(f) {
    var wrap = el("div", {});
    function draw() {
      wrap.textContent = "";
      if (!cur.gates) { cur.gates = []; }
      var open = cur.gates.filter(function (g) { return g.confirm; });
      if (open.length) {
        wrap.appendChild(el("div", { "class": "note" }, [el("p", {}, [el("b", { text: t("confirmTitle", open.length) })]),
          el("p", { text: t("confirmText") }),
          el("button", { type: "button", "class": "small", text: t("acceptAll"), onclick: function () {
            cur.gates.forEach(function (g) { delete g.confirm; }); changed(); draw();
          } })]));
      }
      if (!cur.gates.length) { wrap.appendChild(el("p", { "class": "none", text: t("noGates") })); }
      cur.gates.forEach(function (g, i) { wrap.appendChild(gateCard(g, i, draw)); });
      wrap.appendChild(el("button", { type: "button", "class": "ghost", text: t("addCheck"), onclick: function () {
        cur.gates.push(newGate({})); changed(); draw();
      } }));
      var found = detectedLeft();
      if (found.length) {
        var list = el("ul", { "class": "list" });
        found.forEach(function (g) {
          list.appendChild(el("li", {}, [el("code", { text: g.id + ": " + g.run }), " ",
            el("button", { type: "button", "class": "small", text: t("addThis"), onclick: function () { addDetected(g); draw(); } })]));
        });
        wrap.appendChild(el("div", { "class": "card" }, [el("h3", { text: t("detectedTitle") }), list]));
      }
    }
    draw();
    return el("div", { "class": "field" }, [el("div", { "class": "label" }, [el("b", { text: tx(f.label) }),
      el("span", { "class": "badge guard", title: t("guardsTip"), text: t("guards") }), el("span", { "class": "help", text: tx(f.help) })]), wrap]);
  }
  function detectedLeft() {
    var have = {};
    (cur.gates || []).forEach(function (g) { have[g.id] = true; });
    return (state.detected || []).filter(function (g) { return !have[g.id]; });
  }
  function addDetected(g) {
    var ng = newGate(clone(g));
    cur.gates.push(ng);
    var dp = state.detected_profiles || {};
    boot.gate_profiles.forEach(function (p) { if ((dp[p.value] || []).indexOf(g.id) >= 0) { setProfile(p.value, g.id, true); } });
    changed();
  }

  // ---- agent tools ----
  function toolsEditor(f) {
    var wrap = el("div", { "class": "tools" });
    if (dirty()) { wrap.appendChild(el("div", { "class": "note" }, [el("p", { text: t("unsavedFirst") })])); }
    (state.adapters || []).forEach(function (a) {
      var with_ = (a.with || []).slice();
      var opts = el("div", { "class": "checks" });
      (a.options || []).forEach(function (o) {
        var cb = el("input", { type: "checkbox" });
        cb.checked = with_.indexOf(o.name) >= 0;
        cb.addEventListener("change", function () {
          with_ = with_.filter(function (x) { return x !== o.name; });
          if (cb.checked) { with_.push(o.name); }
        });
        opts.appendChild(el("label", { title: o.summary }, [cb, el("span", { text: o.name })]));
      });
      var buttons = el("div", { "class": "actions" }, [
        el("button", { type: "button", "class": "small", disabled: dirty(), text: a.installed ? t("update") : t("install"),
          onclick: function () { act({ kind: "install", tool: a.name, "with": with_ }, t("toolDone")); } }),
        a.installed ? el("button", { type: "button", "class": "danger", disabled: dirty(), text: t("removeTool"),
          onclick: function () { act({ kind: "remove", tool: a.name }, t("toolDone")); } }) : null]);
      wrap.appendChild(el("div", { "class": "tool" }, [el("div", {}, [el("b", { text: a.name }),
        a.installed ? el("span", { "class": "badge new", text: t("installed") }) : null, el("small", { text: a.summary }),
        (a.options || []).length ? el("div", {}, [el("small", { text: t("options") }), opts]) : null]), buttons]));
    });
    return el("div", { "class": "field" }, [el("div", { "class": "label" }, [el("b", { text: tx(f.label) }),
      el("span", { "class": "help", text: tx(f.help) })]), wrap]);
  }

  // ---- pages ----
  function nav() {
    var box = document.getElementById("nav");
    box.textContent = "";
    var items = [{ id: "overview", title: { en: text.en.overview, ar: text.ar.overview } }].concat(boot.sections);
    items.forEach(function (s) {
      var n = s.fields && cur ? changedKeys(s) : 0;
      box.appendChild(el("button", { type: "button", "aria-current": String(section === s.id), disabled: !state.exists && s.id !== "overview",
        onclick: function () { section = s.id; render(); document.getElementById("main").focus(); } },
      [el("span", { text: tx(s.title) }), n ? el("span", { "class": "count", text: String(n) }) : null]));
    });
  }
  function overview(main) {
    main.appendChild(el("section", { "class": "card" }, [el("h2", { text: t("overview") }), el("p", { "class": "intro", text: t("overviewIntro") })]));
    if (!state.exists) {
      main.appendChild(el("section", { "class": "card" }, [el("h2", { text: t("setupTitle") }), el("p", { text: t("setupText") }),
        el("button", { type: "button", "class": "primary", text: t("setup"), onclick: function () { act({ kind: "init" }, t("setupDone")); } })]));
    }
    if (state.problem) {
      var e = state.problem[lang] || state.problem.en;
      main.appendChild(el("section", { "class": "card" }, [el("h2", { text: t("brokenTitle") }), errNode(e), el("p", { text: t("brokenText") })]));
    }
    if (state.exists) {
      var open = (cur.gates || []).filter(function (g) { return g.confirm; }).length;
      var status = el("ul", { "class": "list" }, [
        el("li", {}, [t("profileIs") + ": ", el("code", { text: cur.profile })]),
        el("li", { text: t("checksAre") + ": " + ((cur.gates || []).map(function (g) { return g.id; }).join(", ") || t("none")) })]);
      var card = el("section", { "class": "card" }, [el("h2", { text: t("status") }), status]);
      if (open) {
        card.appendChild(el("div", { "class": "note" }, [el("p", {}, [el("b", { text: t("confirmTitle", open) })]), el("p", { text: t("confirmText") }),
          el("button", { type: "button", "class": "small", text: t("openChecks"), onclick: function () { section = "checks"; render(); } })]));
      }
      if (detectedLeft().length) {
        card.appendChild(el("p", {}, [t("detectedTitle") + ": " + detectedLeft().map(function (g) { return g.id; }).join(", ") + " ",
          el("button", { type: "button", "class": "small", text: t("openChecks"), onclick: function () { section = "checks"; render(); } })]));
      }
      if (!state.can_confirm && state.confirm_note) {
        var cn = state.confirm_note[lang] || state.confirm_note.en;
        card.appendChild(el("div", { "class": "note" }, [el("p", {}, [el("b", { text: t("noTerminal") })]), el("p", { text: cn.why }), el("p", { text: cn["do"] })]));
      }
      main.appendChild(card);
      if (state.lazy) { main.appendChild(lazyCard(state.lazy)); }
      var saves = el("ul", { "class": "list" });
      (state.saves || []).slice(0, 8).forEach(function (u) {
        saves.appendChild(el("li", {}, [el("span", { text: u.what + " · " }), el("time", { text: (u.at || "").replace("T", " ").slice(0, 16) }), " ",
          u.undone_by ? el("span", { "class": "badge", text: t("undoneBy") }) :
            (u.undoable ? el("button", { type: "button", "class": "small", disabled: dirty(), text: t("undo"),
              onclick: function () { act({ kind: "undo", seq: u.seq }, t("undone")); } }) : el("span", { "class": "badge", title: u.why || "", text: "—" }))]));
      });
      main.appendChild(el("section", { "class": "card" }, [el("h2", { text: t("savesTitle") }),
        (state.saves || []).length ? saves : el("p", { "class": "none", text: t("noSaves") })]));
    }
    main.appendChild(el("section", { "class": "card" }, [el("h2", { text: t("where") }), el("p", {}, [el("code", { text: state.config_path })]),
      el("p", { "class": "intro", text: t("whereText") })]));
    main.appendChild(el("section", { "class": "card" }, [el("h2", { text: t("closeTitle") }), el("p", { "class": "intro", text: t("closeText") }),
      el("button", { type: "button", "class": "ghost", text: t("closeBtn"), onclick: closePage })]));
  }
  function lazyCard(lz) {
    var word = { active: "mandateActive", revoked: "mandateRevoked", none: "mandateNone" }[lz.mandate] || "mandateVoid";
    var card = el("section", { "class": "card" }, [el("h2", { text: t("lazyTitle") }), el("p", { "class": "intro", text: t("lazyIntro") }),
      el("p", {}, [t("mandate") + ": ", el("b", { text: t(word) }), lz.reason && lz.mandate !== "active" ? " (" + lz.reason + ")" : ""])]);
    card.appendChild(el("h3", { text: t("inboxTitle") }));
    if (!(lz.inbox || []).length) { card.appendChild(el("p", { "class": "none", text: t("inboxNone") })); }
    var inbox = el("ul", { "class": "list" });
    (lz.inbox || []).forEach(function (it) {
      inbox.appendChild(el("li", {}, [it.blocks ? el("span", { "class": "badge", text: t("blocks") }) : null, it.blocks ? " " : "", it.what, " ",
        el("code", { text: it.command }), it.why ? el("div", { "class": "intro", text: t("why") + " " + it.why }) : null]));
    });
    if ((lz.inbox || []).length) { card.appendChild(inbox); }
    if ((lz.merges || []).length) {
      card.appendChild(el("h3", { text: t("mergedTitle") + " · " + t("mergedOf", lz.merges.length) + " " + lz.max_unseen_merges }));
      var merged = el("ul", { "class": "list" });
      lz.merges.forEach(function (m) {
        merged.appendChild(el("li", {}, [el("code", { text: m.feature }), " " + (m.title || "") + " · " + m.tier + " ",
          m.look_first ? el("span", { "class": "badge", text: t("lookFirst") }) : null]));
      });
      card.appendChild(merged);
    }
    var areas = Object.keys(lz.areas || {}).sort();
    if (areas.length) {
      card.appendChild(el("h3", { text: t("trustTitle") }));
      card.appendChild(el("ul", { "class": "list" }, areas.map(function (a) {
        return el("li", {}, [el("code", { text: a }), ": " + lz.areas[a].level + " (" + lz.areas[a].streak + ")"]);
      })));
    }
    return card;
  }
  function sectionPage(main, s) {
    var card = el("section", { "class": "card" }, [el("h2", { text: tx(s.title) }), el("p", { "class": "intro", text: tx(s.intro) })]);
    s.fields.forEach(function (f) {
      if (f.kind === "gates") { card.appendChild(gatesEditor(f)); } else if (f.kind === "adapters") { card.appendChild(toolsEditor(f)); } else { card.appendChild(fieldRow(f)); }
    });
    main.appendChild(card);
  }
  function render() {
    applyLang();
    if (closed) { return; }
    var main = document.getElementById("main");
    main.textContent = "";
    if (!state) { return; }
    document.getElementById("path").textContent = state.config_path;
    nav();
    var s = boot.sections.filter(function (x) { return x.id === section; })[0];
    if (s && state.exists) { sectionPage(main, s); } else { section = "overview"; overview(main); }
    bar();
  }

  // ---- checking and saving ----
  function bar() {
    var footer = document.getElementById("bar"), st = document.getElementById("status"), rv = document.getElementById("review");
    footer.hidden = !dirty();
    if (!dirty()) { return; }
    st.className = "status";
    st.textContent = "";
    if (!last) { st.textContent = t("checking"); rv.disabled = true; return; }
    if (last.error) { st.className = "status bad"; st.textContent = t("problem") + " " + last.error.what + (last.error.why ? " (" + last.error.why + ")" : ""); rv.disabled = true; return; }
    var n = (last.check.changes || []).length;
    var msg = n === 1 ? t("oneChange") : t("nChanges", n);
    if ((last.check.weakens || []).length) { msg += " · " + t("nWeaken", last.check.weakens.length); }
    st.textContent = n ? msg : t("noChanges");
    rv.disabled = n === 0;
  }
  function changed() {
    last = null;
    nav();
    bar();
    if (timer) { window.clearTimeout(timer); }
    timer = window.setTimeout(check, 400);
  }
  function check() {
    if (!dirty()) { bar(); return Promise.resolve(); }
    var sent = clone(cur);
    return api("POST", "/api/check", { kind: "save", config: sent, base_sha: state.sha }).then(function (res) {
      if (!same(sent, cur)) { return; }
      last = res.status === 200 ? { check: res.data } : { error: errOf(res) };
      bar();
    });
  }
  function sheet(title, body, actions) {
    var box = document.getElementById("sheet");
    document.getElementById("sheet-title").textContent = title;
    var b = document.getElementById("sheet-body"), a = document.getElementById("sheet-actions");
    b.textContent = ""; a.textContent = "";
    body.forEach(function (n) { if (n) { b.appendChild(n); } });
    actions.forEach(function (n) { a.appendChild(n); });
    box.hidden = false;
    var first = a.querySelector("button");
    if (first) { first.focus(); }
  }
  function closeSheet() { document.getElementById("sheet").hidden = true; }
  function labelOf(key) {
    if (key.indexOf("gates.") === 0) { return t("gateKey").replace("{id}", key.slice(6)); }
    return fields[key] ? tx(fields[key].label) : key;
  }
  function changeList(list) {
    var box = el("div", {});
    (list || []).forEach(function (c) {
      box.appendChild(el("div", { "class": "change" }, [el("div", {}, [el("b", { text: labelOf(c.key) }), el("span", { "class": "key", text: " " + c.key })]),
        el("div", { "class": "v" }, [el("span", { text: show(c.from) }), " → ", el("b", { text: show(c.to) })])]));
    });
    return box;
  }
  function weakNote(w) {
    if (!w || !w.length) { return null; }
    var ul = el("ul", { "class": "list" });
    w.forEach(function (x) { ul.appendChild(el("li", { text: x })); });
    return el("div", { "class": "note" }, [el("p", {}, [el("b", { text: t("weakTitle") })]), ul, el("p", { text: t("weakIntro") })]);
  }
  document.getElementById("review").addEventListener("click", function () {
    check().then(function () {
      if (!last || last.error) { return; }
      sheet(t("reviewTitle"), [el("p", { text: t("reviewIntro") }), changeList(last.check.changes), weakNote(last.check.weakens)], [
        el("button", { type: "button", "class": "primary", text: t("save"), onclick: function () { act({ kind: "save", config: clone(cur), base_sha: state.sha }, t("saved")); } }),
        el("button", { type: "button", "class": "ghost", text: t("cancel"), onclick: closeSheet })]);
    });
  });
  document.getElementById("discard").addEventListener("click", function () { cur = clone(orig); last = null; render(); });
  document.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && !document.getElementById("sheet").hidden && !document.querySelector("#sheet .spin")) { closeSheet(); }
  });
  window.addEventListener("beforeunload", function (e) { if (dirty() && !closed) { e.preventDefault(); e.returnValue = t("leave"); } });

  function failed(res) {
    var e = errOf(res);
    var conflict = res.status === 409 && e.code === "AR-E1202";
    sheet(t("failedTitle"), [errNode(e)], [
      conflict ? el("button", { type: "button", "class": "primary", text: t("reload"), onclick: function () { closeSheet(); load(); } }) : null,
      el("button", { type: "button", "class": "ghost", text: t("close"), onclick: closeSheet })].filter(Boolean));
  }
  function act(action, done) {
    sheet(t("checking"), [el("p", {}, [el("span", { "class": "spin" }), t("checking")])], []);
    api("POST", "/api/apply", action).then(function (res) {
      if (res.status === 200) { closeSheet(); toast(done); load(); return; }
      if (res.status === 202) { wait(res.data, done); return; }
      failed(res);
    });
  }
  function wait(p, done) {
    sheet(t("waitTitle"), [el("p", { text: t("waitIntro") }), weakNote(p.weakens), el("p", { "class": "code" }, [el("span", { "class": "spin" }), t("waiting")])], []);
    function poll() {
      api("GET", "/api/pending?id=" + encodeURIComponent(p.id)).then(function (res) {
        if (res.status !== 200) { failed(res); return; }
        if (res.data.state === "waiting") { window.setTimeout(poll, 1000); return; }
        if (res.data.state === "done") { closeSheet(); toast(done); load(); return; }
        failed({ status: 400, data: { error: res.data.error } });
      });
    }
    window.setTimeout(poll, 800);
  }
  function closePage() {
    api("POST", "/api/close", {}).then(function () {
      closed = true;
      document.getElementById("bar").hidden = true;
      document.getElementById("nav").textContent = "";
      var main = document.getElementById("main");
      main.textContent = "";
      main.appendChild(el("section", { "class": "card" }, [el("h2", { text: t("closed") })]));
    });
  }
  var toastTimer = null;
  function toast(msg) {
    var n = document.getElementById("toast");
    n.textContent = msg;
    n.hidden = false;
    if (toastTimer) { window.clearTimeout(toastTimer); }
    toastTimer = window.setTimeout(function () { n.hidden = true; }, 4000);
  }

  function load() {
    return api("GET", "/api/state").then(function (res) {
      if (res.status !== 200) {
        var main = document.getElementById("main");
        main.textContent = "";
        main.appendChild(errNode(errOf(res)));
        return;
      }
      state = res.data;
      orig = clone(state.config);
      cur = clone(state.config);
      last = null;
      render();
    });
  }
  applyLang();
  load();
}());
