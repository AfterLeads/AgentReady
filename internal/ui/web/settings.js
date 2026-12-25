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
      options: "Options:", removeTool: "Remove", toolDone: "Done.", toolSaid: "Done, with a word on what was left out", presetSet: "The profile also set {n} settings to its own values.",
      unknownErr: "Something went wrong. Reload the page and try again.", leave: "You have unsaved changes.",
      conflictNote: "Reload the page to see the file as it is now.", gateKey: "check {id}", newGate: "new check",
      lazyTitle: "Lazy mode", lazyIntro: "AgentReady merges into each phase's branch for you within the mandate you approved, and asks you only when it should.",
      mandate: "Mandate", mandateActive: "holds", mandateNone: "none yet", mandateRevoked: "revoked", mandateVoid: "no longer holds",
      inboxTitle: "Waiting on you", inboxNone: "Nothing waits on you.", blocks: "the run waits for this",
      mergedTitle: "Merged for you since your last look", mergedOf: "{n} of at most", lookFirst: "look at this first",
      trustTitle: "Trust earned per area", why: "Why:",
      lazyOn: "on", lazyOff: "off", lazyHalf: "only half on", lazyIs: "Lazy mode is",
      lazyOffText: "Approvals follow your profile. With Lazy mode on, AgentReady approves the routine merges of a plan you approved, and stops for the risky ones. It approves nothing until you approve a plan at your terminal.",
      lazyHalfText: "Nothing is approved for you, because these settings do not fit the lazy profile:",
      lazyTurnOn: "Switch Lazy mode on", lazyTurnOff: "Switch Lazy mode off", lazyFull: "Switch it on fully",
      lazyPicked: "{n} settings changed on this page. Press Review and save to apply them.",
      lazyWillBe: "Not saved yet: it will be", lazyWaits: "Press Review and save to apply it, or take it back.", lazyBack: "Take it back",
      lazyHeld: "Lazy mode was switched off without you, so the production bar still counts at the end of the plan until you switch it off yourself in your terminal:",
      lazyKept: "Still stricter until then:",
      cockpitTitle: "What Lazy mode is doing", cockpitIntro: "Run the commands below in your terminal.",
      chatTitle: "Commands in your agent tool",
      chatIntro: "Type these in the chat of your agent tool. AgentReady answers them itself, before the agent sees them; the same words written by an agent do nothing.",
      chatIn: "They work in:", chatNone: "Install the adapter of your tool under Agent tools to use them.",
      chatChannel: "Approving here also needs prompt-hook under Profile and approvals.", openApprovals: "Open Profile and approvals",
      chatNeeds: "commands need the option {n}", chatGone: "the option {n} is on, but its file was not written; press Update under Agent tools to see why", openTools: "Open Agent tools", chatYes: "commands work",
      stopTitle: "All work is stopped", stopText: "Every command that changes something refuses, saving here too, until you clear the stop in your terminal:",
      remoteTitle: "A git remote is not the one you trusted", remoteNew: "A git remote is not trusted yet",
      remoteWas: "Trusted address:", remoteChanged: "What changed:",
      remoteText: "Protected branches do not follow it until you look at its address and run this in your terminal:"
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
      options: "خيارات:", removeTool: "إزالة", toolDone: "تم.", toolSaid: "تم، مع تنبيه إلى ما لم يُكتب", presetSet: "ضبط الوضع أيضًا {n} من الإعدادات على قيمه الخاصة.",
      unknownErr: "حدث خطأ. أعد تحميل الصفحة وحاول مرة أخرى.", leave: "لديك تغييرات غير محفوظة.",
      conflictNote: "أعد تحميل الصفحة لترى الملف كما هو الآن.", gateKey: "الفحص {id}", newGate: "فحص جديد",
      lazyTitle: "الوضع الكسول", lazyIntro: "يدمج AgentReady في فرع كل مرحلة نيابة عنك ضمن التفويض الذي وافقت عليه، ولا يسألك إلا حين يجب.",
      mandate: "التفويض", mandateActive: "سارٍ", mandateNone: "لا يوجد بعد", mandateRevoked: "مسحوب", mandateVoid: "لم يعد ساريًا",
      inboxTitle: "بانتظارك", inboxNone: "لا شيء بانتظارك.", blocks: "التشغيل ينتظر هذا",
      mergedTitle: "ما دُمج نيابة عنك منذ آخر مراجعة", mergedOf: "{n} من أصل", lookFirst: "راجع هذا أولًا",
      trustTitle: "الثقة المكتسبة في كل مجال", why: "السبب:",
      lazyOn: "مفعّل", lazyOff: "متوقف", lazyHalf: "مفعّل جزئيًا فقط", lazyIs: "الوضع الكسول",
      lazyOffText: "تتبع الموافقات الوضع الذي اخترته. مع الوضع الكسول يوافق AgentReady على عمليات الدمج الروتينية في خطة وافقت عليها، ويتوقف عند الخطرة منها. ولا يوافق على شيء قبل أن توافق على خطة في الطرفية.",
      lazyHalfText: "لا يُوافق على شيء نيابة عنك، لأن هذه الإعدادات لا تناسب الوضع lazy:",
      lazyTurnOn: "تشغيل الوضع الكسول", lazyTurnOff: "إيقاف الوضع الكسول", lazyFull: "تشغيله بالكامل",
      lazyPicked: "تغيّر {n} من الإعدادات في هذه الصفحة. اضغط مراجعة وحفظ لتطبيقها.",
      lazyWillBe: "لم يُحفظ بعد، وسيصبح", lazyWaits: "اضغط مراجعة وحفظ لتطبيقه، أو تراجع عنه.", lazyBack: "تراجع عنه",
      lazyHeld: "أُوقف الوضع الكسول من دونك، فتبقى شروط الجاهزية للإنتاج سارية في نهاية الخطة حتى توقفه أنت من الطرفية:",
      lazyKept: "وتبقى هذه الإعدادات أشد حتى ذلك الحين:",
      cockpitTitle: "ما يفعله الوضع الكسول", cockpitIntro: "شغّل الأوامر أدناه في الطرفية.",
      chatTitle: "أوامر داخل أداة الوكيل",
      chatIntro: "اكتب هذه الأوامر في محادثة أداة الوكيل. يجيب عنها AgentReady بنفسه قبل أن يراها الوكيل، ولا أثر للكلمات نفسها إذا كتبها وكيل.",
      chatIn: "تعمل في:", chatNone: "ثبّت محوّل أداتك من صفحة أدوات الوكيل لاستعمالها.",
      chatChannel: "الموافقة من هنا تحتاج أيضًا إلى تفعيل prompt-hook في الوضع والموافقات.", openApprovals: "فتح الوضع والموافقات",
      chatNeeds: "تحتاج الأوامر إلى الخيار {n}", chatGone: "الخيار {n} مفعّل لكن ملفه لم يُكتب؛ اضغط تحديث في أدوات الوكيل لترى السبب", openTools: "فتح أدوات الوكيل", chatYes: "الأوامر تعمل",
      stopTitle: "كل العمل متوقف", stopText: "يُرفض كل أمر يغيّر شيئًا، ومنه الحفظ هنا، حتى تلغي الإيقاف في الطرفية:",
      remoteTitle: "أحد مستودعات git البعيدة ليس الذي وثقت به", remoteNew: "مستودع git بعيد لم تثق به بعد",
      remoteWas: "العنوان الموثوق به:", remoteChanged: "ما تغيّر:",
      remoteText: "لا تتبعه الفروع المحمية حتى تنظر في عنوانه وتشغّل هذا في الطرفية:"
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
  var touched = {}; // the settings the person changed by hand since the last load, by key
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

  // choose puts a value the person picked into the page.
  function choose(key, v) {
    if (key === "profile") {
      var n = useProfile(v);
      render();
      if (n) { toast(t("presetSet", n)); }
      return;
    }
    set(cur, key, v);
    touched[key] = clone(v);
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
      choose(f.key, v);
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
          choose(f.key, clone(d)); changed(); render();
        } }));
      }
      row.appendChild(meta);
    }
    return row;
  }
  // useProfile puts a profile and the settings it gives into the page, and answers how many settings that changed. It
  // starts from what is saved each time, so going through several profiles leaves nothing of the ones in between, and
  // from the settings Lazy mode replaced when it is the saved one. A value the person chose, saved or on this page,
  // stays. Lazy mode needs some of them, so those change in any case, and never to something looser. full completes a
  // Lazy mode that is saved half on; without it the way back to the saved profile is what is saved.
  function people(list) { return (list || []).filter(function (c) { return c !== "mandate" && c !== "auto"; }); }
  function useProfile(profile, full) {
    var presets = state.presets || {}, next = presets[profile], ch = "approval.channels", n = 0;
    var base = profile !== orig.profile && orig.profile === "lazy" && state.lazy_off ? state.lazy_off : orig;
    var own = presets[base.profile] || {}, back = profile === base.profile, lazy = profile === "lazy" && (!back || full);
    function put(k, v) { if (!same(get(cur, k), v)) { set(cur, k, clone(v)); n++; } }
    cur.profile = profile;
    if (!next) { return 0; }
    function value(k) {
      if (k in touched) { return touched[k]; }
      if (lazy && state.lazy_on) { return get(state.lazy_on, k); }
      return back || !same(get(base, k), own[k]) ? get(base, k) : next[k];
    }
    Object.keys(next).forEach(function (k) { if (k !== ch) { put(k, value(k)); } });
    var list = ch in touched ? touched[ch] : get(base, ch);
    if (lazy) {
      ["approval.granularity", "scope.enforcement", "budgets.mode"].forEach(function (k) { put(k, next[k]); });
      put("approval.phase_gate", "human");
      put("planning.min_completeness", Math.max(get(cur, "planning.min_completeness") || 0, next["planning.min_completeness"] || 0));
      list = (people(list).length ? people(list) : ["tty"]).concat(["mandate"]);
    } else if (profile === "sandbox") {
      list = back || (list || []).indexOf("auto") >= 0 ? list : next[ch];
    } else if (!back || ch in touched) {
      list = (people(list).length ? people(list) : ["tty"]).concat(profile === "lazy" ? ["mandate"] : []);
    }
    put(ch, list);
    return n;
  }
  // The buttons of the Lazy mode card do what "agentready lazy on" and "agentready lazy off" do.
  function switchLazy(on) {
    useProfile(on ? "lazy" : (orig.profile === "lazy" && state.lazy_off ? state.lazy_off.profile : orig.profile), on);
    changed();
    var n = 0;
    boot.sections.forEach(function (sec) { n += changedKeys(sec); });
    render();
    if (n) { toast(t("lazyPicked", n)); }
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
        opts.appendChild(el("label", { title: tx(o.summary) }, [cb, el("span", { text: o.name })]));
      });
      var buttons = el("div", { "class": "actions" }, [
        el("button", { type: "button", "class": "small", disabled: dirty(), text: a.installed ? t("update") : t("install"),
          onclick: function () { act({ kind: "install", tool: a.name, "with": with_ }, t("toolDone")); } }),
        a.installed ? el("button", { type: "button", "class": "danger", disabled: dirty(), text: t("removeTool"),
          onclick: function () { act({ kind: "remove", tool: a.name }, t("toolDone")); } }) : null]);
      wrap.appendChild(el("div", { "class": "tool" }, [el("div", {}, [el("b", { text: a.name }),
        a.installed ? el("span", { "class": "badge new", text: t("installed") }) : null,
        a.chat ? el("span", { "class": "badge", text: t("chatYes") }) : (a.chat_needs ? el("span", { "class": "badge", text: t(a.chat_gone ? "chatGone" : "chatNeeds", a.chat_needs) }) : null),
        el("small", { text: tx(a.summary) }),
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
      if (state.stop) {
        card.appendChild(el("div", { "class": "note bad" }, [el("p", {}, [el("b", { text: t("stopTitle") }), state.stop.reason ? " (" : "",
          state.stop.reason ? el("bdi", { text: state.stop.reason }) : "", state.stop.reason ? ")" : ""]),
          el("p", {}, [t("stopText") + " ", el("code", { text: "agentready stop --clear" })])]));
      }
      (state.remotes || []).forEach(function (r) {
        card.appendChild(el("div", { "class": "note" }, [
          el("p", {}, [el("b", { text: t(r.state === "new" ? "remoteNew" : "remoteTitle") }), " ", el("code", { "class": "ltr", text: r.name + " " + r.url })]),
          r.was ? el("p", {}, [t("remoteWas") + " ", el("code", { "class": "ltr", text: r.was })]) : null,
          (r.changed || []).length ? el("p", {}, [t("remoteChanged") + " ", el("code", { "class": "ltr", text: r.changed.join(", ") })]) : null,
          el("p", {}, [t("remoteText") + " ", el("code", { "class": "ltr", text: r.trust })])]));
      });
      main.appendChild(card);
      if (!state.problem) { main.appendChild(lazySwitch()); }
      if (state.lazy && !(state.lazy_gaps || []).length) { main.appendChild(lazyCard(state.lazy)); }
      main.appendChild(chatCard());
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
  function lazySwitch() {
    var gaps = state.lazy_gaps || [], saved = orig.profile === "lazy", on = cur.profile === "lazy", kept = state.lazy_kept || [];
    var waits = on !== saved || (on && gaps.length && dirty() && same(get(cur, "approval.granularity"), "phase") &&
      (get(cur, "approval.channels") || []).indexOf("mandate") >= 0);
    var half = saved && gaps.length;
    var card = el("section", { "class": "card", id: "lazy-switch" }, [el("h2", { text: t("lazyTitle") }),
      el("p", {}, [t("lazyIs") + " ", el("b", { text: t(half ? "lazyHalf" : saved ? "lazyOn" : "lazyOff") }), "."])]);
    if (waits) {
      card.appendChild(el("p", { "class": "note" }, [el("b", { text: t("lazyWillBe") + " " + t(on ? "lazyOn" : "lazyOff") + "." }), " " + t("lazyWaits")]));
      card.appendChild(el("div", { "class": "actions" }, [el("button", { type: "button", "class": "ghost", id: "lazy-back", text: t("lazyBack"), onclick: function () {
        useProfile(orig.profile); changed(); render();
      } })]));
      return card;
    }
    card.appendChild(el("p", { "class": "intro", text: t(half ? "lazyHalfText" : saved ? "lazyIntro" : "lazyOffText") }));
    if (half) { card.appendChild(el("ul", { "class": "list" }, gaps.map(function (g) { return el("li", { text: tx(g) }); }))); }
    if (state.lazy_held) {
      card.appendChild(el("div", { "class": "note", id: "lazy-held" }, [el("p", {}, [t("lazyHeld") + " ", el("code", { "class": "ltr", text: "agentready lazy off" })]),
        kept.length ? el("p", {}, [t("lazyKept") + " ", el("code", { "class": "ltr", text: kept.join(", ") })]) : null]));
    }
    var buttons = el("div", { "class": "actions" }, []);
    if (!saved || half) { buttons.appendChild(el("button", { type: "button", "class": "primary", id: "lazy-on", text: t(saved ? "lazyFull" : "lazyTurnOn"), onclick: function () { switchLazy(true); } })); }
    if (saved) { buttons.appendChild(el("button", { type: "button", "class": "ghost", id: "lazy-off", text: t("lazyTurnOff"), onclick: function () { switchLazy(false); } })); }
    card.appendChild(buttons);
    return card;
  }
  function openSection(id, label) {
    return el("button", { type: "button", "class": "small", text: label, onclick: function () { section = id; render(); } });
  }
  function chatCard() {
    var ready = (state.adapters || []).filter(function (a) { return a.chat; });
    var waits = (state.adapters || []).filter(function (a) { return a.chat_needs; });
    var hook = (get(state.config, "approval.channels") || []).indexOf("prompt-hook") >= 0;
    return el("section", { "class": "card", id: "chat-commands" }, [el("h2", { text: t("chatTitle") }), el("p", { "class": "intro", text: t("chatIntro") }),
      ready.length ? el("p", { text: t("chatIn") }) : (waits.length ? null : el("p", { text: t("chatNone") })),
      ready.length ? el("ul", { "class": "list" }, ready.map(function (a) {
        return el("li", {}, [el("b", { text: a.name }), tx(a.chat_how) ? ": " + tx(a.chat_how) : ""]);
      })) : null,
      el("div", {}, waits.map(function (a) {
        return el("p", {}, [el("b", { text: a.name }), ": " + t(a.chat_gone ? "chatGone" : "chatNeeds", a.chat_needs) + " ", openSection("tools", t("openTools"))]);
      })),
      ready.length && !hook ? el("p", {}, [t("chatChannel") + " ", openSection("approvals", t("openApprovals"))]) : null,
      el("ul", { "class": "list" }, (boot.chat_uses || []).map(function (u) {
        return el("li", {}, [el("code", { "class": "ltr", text: u.form }), el("div", { "class": "intro", text: tx(u.what) })]);
      }))]);
  }
  function lazyCard(lz) {
    var word = { active: "mandateActive", revoked: "mandateRevoked", none: "mandateNone" }[lz.mandate] || "mandateVoid";
    var card = el("section", { "class": "card" }, [el("h2", { text: t("cockpitTitle") }), el("p", { "class": "intro", text: t("cockpitIntro") }),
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
    var main = document.getElementById("main"), active = document.activeElement;
    var inside = active && main.contains(active), focus = inside ? active.id : "";
    main.textContent = "";
    if (!state) { return; }
    document.getElementById("path").textContent = state.config_path;
    nav();
    var s = boot.sections.filter(function (x) { return x.id === section; })[0];
    if (s && state.exists) { sectionPage(main, s); } else { section = "overview"; overview(main); }
    bar();
    if (inside) { // the page was drawn again: the keyboard stays where it was
      var again = document.getElementById(focus) || (focus.indexOf("lazy-") === 0 &&
        (document.getElementById("lazy-back") || document.getElementById("lazy-on") || document.getElementById("lazy-off"))) || main;
      again.focus({ preventScroll: true });
    }
  }

  // ---- checking and saving ----
  // moved reports an error that says the file is no longer what this page shows, which loading it again settles.
  function moved(e) { return e.code === "AR-E1202" || e.code === "AR-E1206"; }
  function reloadButton(cls) {
    return el("button", { type: "button", "class": cls, text: t("reload"), onclick: function () { closeSheet(); load(); } });
  }
  function bar() {
    var footer = document.getElementById("bar"), st = document.getElementById("status"), rv = document.getElementById("review");
    footer.hidden = !dirty();
    if (!dirty()) { return; }
    st.className = "status";
    st.textContent = "";
    if (!last) { st.textContent = t("checking"); rv.disabled = true; return; }
    if (last.error) {
      st.className = "status bad"; st.textContent = t("problem") + " " + last.error.what + (last.error.why ? " (" + last.error.why + ")" : ""); rv.disabled = true;
      if (moved(last.error)) { st.appendChild(document.createTextNode(" ")); st.appendChild(reloadButton("small")); }
      return;
    }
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
  document.getElementById("discard").addEventListener("click", function () { cur = clone(orig); touched = {}; last = null; render(); });
  document.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && !document.getElementById("sheet").hidden && !document.querySelector("#sheet .spin")) { closeSheet(); }
  });
  window.addEventListener("beforeunload", function (e) { if (dirty() && !closed) { e.preventDefault(); e.returnValue = t("leave"); } });

  function failed(res) {
    var e = errOf(res);
    sheet(t("failedTitle"), [errNode(e)], [moved(e) ? reloadButton("primary") : null,
      el("button", { type: "button", "class": "ghost", text: t("close"), onclick: closeSheet })].filter(Boolean));
  }
  // finished ends an action: with what an install left out or wants to say, when there is something.
  function finished(result, done) {
    var said = [];
    ((result && result.adapters) || []).forEach(function (c) { said = said.concat(c.skipped || [], c.notes || []); });
    load();
    if (!said.length) { closeSheet(); toast(done); return; }
    sheet(t("toolSaid"), [el("ul", { "class": "list ltr" }, said.map(function (x) { return el("li", { dir: "ltr", text: x }); }))],
      [el("button", { type: "button", "class": "primary", text: t("close"), onclick: closeSheet })]);
  }
  function act(action, done) {
    sheet(t("checking"), [el("p", {}, [el("span", { "class": "spin" }), t("checking")])], []);
    api("POST", "/api/apply", action).then(function (res) {
      if (res.status === 200) { finished(res.data.result, done); return; }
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
        if (res.data.state === "done") { finished(res.data.result, done); return; }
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

  // complete adds the settings that the file leaves out at their value of "nothing", so that a setting switched on and
  // off again counts as unchanged.
  function complete(c) {
    boot.sections.forEach(function (sec) {
      sec.fields.forEach(function (f) {
        if ((f.covers || []).length || get(c, f.key) !== undefined && get(c, f.key) !== null) { return; }
        var empty = { bool: false, int: 0, multi: [], list: [], objects: [] }[f.kind];
        set(c, f.key, empty === undefined ? "" : empty);
      });
    });
    return c;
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
      orig = complete(clone(state.config));
      cur = clone(orig);
      last = null;
      touched = {};
      render();
    });
  }
  applyLang();
  load();
}());
