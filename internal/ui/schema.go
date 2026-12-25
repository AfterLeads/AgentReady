package ui

import (
	"strings"

	"github.com/afterleads/agentready/internal/chatcmd"
	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/review"
)

// T is a text in the page's two languages.
type T struct {
	EN string `json:"en"`
	AR string `json:"ar"`
}

// Field kinds. A special kind has its own editor on the page and covers the keys listed in Covers.
const (
	KindBool     = "bool"     // on or off
	KindInt      = "int"      // a whole number
	KindText     = "text"     // one line of text
	KindRegex    = "regex"    // a regular expression
	KindChoice   = "choice"   // one of Choices
	KindMulti    = "multi"    // any of Choices
	KindList     = "list"     // a list of free texts, one per line
	KindObjects  = "objects"  // a list of entries, each with the Sub fields
	KindGates    = "gates"    // the checks and the profiles that run them
	KindAdapters = "adapters" // the agent tools: install and remove
)

// Choice is one allowed value of a choice or multi field.
type Choice struct {
	Value string `json:"value"`
	Label T      `json:"label"`
}

// Field is one setting on the page. Key is the dotted config.yaml key (YAML and JSON names are the same); a sub
// field of an objects field has the entry's own key.
type Field struct {
	Key     string   `json:"key"`
	Kind    string   `json:"kind"`
	Label   T        `json:"label"`
	Help    T        `json:"help"`
	Choices []Choice `json:"choices,omitempty"`
	Sub     []Field  `json:"sub,omitempty"`
	Min     *int     `json:"min,omitempty"`
	Max     *int     `json:"max,omitempty"`
	// Guards marks a setting of the protection policy: loosening it needs a person at the terminal.
	Guards bool `json:"guards,omitempty"`
	// Covers are the config keys a special field edits.
	Covers []string `json:"covers,omitempty"`
}

// Section is one page of settings.
type Section struct {
	ID     string  `json:"id"`
	Title  T       `json:"title"`
	Intro  T       `json:"intro"`
	Fields []Field `json:"fields"`
}

func n(v int) *int { return &v }

func ch(values ...string) []Choice {
	out := make([]Choice, 0, len(values))
	for _, v := range values {
		out = append(out, Choice{Value: v, Label: T{EN: v, AR: v}})
	}
	return out
}

func lc(value, en, ar string) Choice { return Choice{Value: value, Label: T{EN: en, AR: ar}} }

// f builds a field; helpAR is the Arabic explanation, and the English one comes from the configuration's own
// description of the key unless helpEN is given.
func f(key, kind, en, ar, helpAR string) Field {
	return Field{Key: key, Kind: kind, Label: T{EN: en, AR: ar}, Help: T{AR: helpAR}}
}

func (x Field) choices(c ...Choice) Field { x.Choices = c; return x }
func (x Field) min(v int) Field           { x.Min = n(v); return x }
func (x Field) max(v int) Field           { x.Max = n(v); return x }
func (x Field) guards() Field             { x.Guards = true; return x }
func (x Field) en(help string) Field      { x.Help.EN = help; return x }
func (x Field) sub(s ...Field) Field      { x.Sub = s; return x }

// Schema returns every section of the settings page. Every key of config.yaml is on it (a test proves it), with a
// plain explanation in English and Arabic.
func Schema() []Section {
	lenses := review.LensIDs("feature")
	secs := []Section{
		{ID: "checks", Title: T{"Checks", "الفحوص"},
			Intro: T{"The commands that prove the work is good: build, lint and tests. Choose when each one runs.",
				"الأوامر التي تثبت أن العمل سليم: البناء والتدقيق والاختبارات. اختر متى يعمل كل منها."},
			Fields: []Field{
				{Key: "gates", Kind: KindGates, Label: T{"Checks and when they run", "الفحوص ومتى تعمل"},
					Help: T{"Each check is a command. Tick the moments it must pass: after a task, before a feature is done, before a merge, at the end of a phase, when the agent stops, before a release.",
						"كل فحص أمر يُشغَّل. ضع علامة على اللحظات التي يجب أن ينجح فيها: بعد مهمة، وقبل اكتمال ميزة، وقبل الدمج، وفي نهاية مرحلة، وعند توقف الوكيل، وقبل الإصدار."},
					Guards: true,
					Covers: []string{"gates", "gate_profiles.task", "gate_profiles.feature", "gate_profiles.merge", "gate_profiles.phase",
						"gate_profiles.stop", "gate_profiles.release"}},
				f("tests.globs", KindList, "Where the tests are", "أماكن الاختبارات", "أنماط الملفات التي تحوي الاختبارات، نمط في كل سطر، مثل **/*_test.go"),
				f("tests.criterion_pattern", KindRegex, "Name pattern of acceptance criteria", "نمط أسماء معايير القبول", "نمط يتعرّف به المحرك على معرّف معيار القبول داخل اسم الاختبار"),
			}},
		{ID: "approvals", Title: T{"Profile and approvals", "الوضع والموافقات"},
			Intro: T{"How strict AgentReady is, and how a person approves the work.", "مدى صرامة AgentReady، وكيف يوافق شخص على العمل."},
			Fields: []Field{
				f("profile", KindChoice, "Profile", "الوضع", "مجموعة إعدادات جاهزة: guarded للعمل العادي المحمي، وphase-gated للموافقة مرة لكل مرحلة، وsandbox للتجربة دون موافقات بشرية، وlazy لموافقات أقل بكثير ضمن تفويض محكوم بدرجة الخطر").
					choices(lc("guarded", "guarded: protected everyday work", "guarded: عمل يومي محمي"),
						lc("phase-gated", "phase-gated: one approval per phase", "phase-gated: موافقة واحدة لكل مرحلة"),
						lc("sandbox", "sandbox: experiments, no human approval", "sandbox: تجارب دون موافقة بشرية"),
						lc("lazy", "lazy: far fewer approvals, within a mandate by risk", "lazy: موافقات أقل بكثير ضمن تفويض حسب الخطر")).guards(),
				f("approval.channels", KindMulti, "Where a person may approve", "أين يوافق الشخص", "الطرق التي يوافق بها شخص: tty في الطرفية، وprompt-hook داخل أداة الوكيل، وgithub-pr بدمج طلب السحب، وauto في وضع sandbox فقط، وmandate في وضع lazy فقط حيث يوافق المحرك ضمن التفويض").
					choices(lc("tty", "tty: in the terminal", "tty: في الطرفية"), lc("prompt-hook", "prompt-hook: inside the agent tool", "prompt-hook: داخل أداة الوكيل"),
						lc("github-pr", "github-pr: by merging a pull request", "github-pr: بدمج طلب سحب"), lc("auto", "auto: automatic (sandbox only)", "auto: تلقائي (sandbox فقط)"),
						lc("mandate", "mandate: within the mandate (lazy only)", "mandate: ضمن التفويض (lazy فقط)")).guards(),
				f("approval.granularity", KindChoice, "One approval covers", "الموافقة الواحدة تشمل", "هل تغطي الموافقة الواحدة ميزة واحدة، أم مرحلة كاملة على فرع دمج").
					choices(lc("feature", "one feature", "ميزة واحدة"), lc("phase", "a whole phase", "مرحلة كاملة")).guards(),
				f("approval.expiry_hours", KindInt, "Hours a request stays open", "ساعات صلاحية الطلب", "عدد الساعات التي يبقى فيها طلب الموافقة صالحًا").min(1).guards(),
				f("approval.require_human_test", KindBool, "Ask for human test steps", "طلب خطوات اختبار بشرية", "تحتاج الميزة إلى خطوات يختبرها شخص بيده، أو سببًا لعدم وجودها").guards(),
				f("approval.phase_gate", KindChoice, "Closing a phase", "إغلاق المرحلة", "هل يحتاج إغلاق المرحلة إلى موافقة شخص (human) أم لا (auto)").
					choices(lc("human", "needs a person", "يحتاج إلى شخص"), lc("auto", "automatic", "تلقائي")).guards(),
				f("approval.lazy_at_terminal", KindBool, "Lazy mode only at the terminal", "الوضع الكسول من الطرفية فقط", "عند تفعيله لا يُشغَّل الوضع الكسول إلا من الطرفية أو من هذه الصفحة، لا بكتابة /agentready-lazy on في أداة الوكيل").guards(),
				f("triggers", KindMulti, "When to call a person", "متى يُستدعى شخص", "الأحداث التي توقف الوكيل وتطلب تدخل شخص").
					choices(ch("approval", "request", "escalation", "integrity", "stop", "environment")...).guards(),
			}},
		{ID: "lazy", Title: T{"Lazy mode", "الوضع الكسول"},
			Intro: T{"What AgentReady may approve for you once you approved the plan. These settings count while Lazy mode is on; switch it on or off in the Overview. Each change gets a risk tier from T0 (safe) to T3 (needs you).",
				"ما يحق لـ AgentReady الموافقة عليه نيابة عنك بعد موافقتك على الخطة. تسري هذه الإعدادات ما دام الوضع الكسول مفعّلًا؛ شغّله أو أوقفه من النظرة العامة. يأخذ كل تغيير درجة خطر من T0 (آمن) إلى T3 (يحتاج إليك)."},
			Fields: []Field{
				f("lazy.auto_tier", KindChoice, "Approved without a listing", "يُوافق عليه دون إدراج", "أعلى درجة خطر يوافق عليها المحرك دون أن يدرجها لك").
					choices(lc("T0", "T0: only the safest changes", "T0: أكثر التغييرات أمانًا فقط"), lc("T1", "T1: ordinary changes", "T1: التغييرات العادية"),
						lc("T2", "T2: also wider changes", "T2: والتغييرات الأوسع أيضًا")).guards(),
				f("lazy.checkpoint_tier", KindChoice, "Approved and listed for a look", "يُوافق عليه ويُدرج لنظرة", "أعلى درجة خطر يوافق عليها المحرك ويدرجها في نقطة المراجعة التالية؛ وما فوقها تقرره أنت").
					choices(lc("T1", "T1: ordinary changes", "T1: التغييرات العادية"), lc("T2", "T2: also wider changes", "T2: والتغييرات الأوسع أيضًا")).guards(),
				f("lazy.independence", KindChoice, "How separate the reviewers are", "مدى استقلال المراجعين", "أقل فصل مقبول بين المراجع والمنفذ: عائلة نماذج أخرى، أو نموذج آخر من العائلة نفسها، أو النموذج نفسه في جلسات جديدة، أو تلقائي مع ضمانات إضافية").
					choices(lc("auto", "auto: what is set up, with extra safeguards", "تلقائي: ما هو مُعدّ، مع ضمانات إضافية"),
						lc("family", "family: another model family", "family: عائلة نماذج أخرى"), lc("model", "model: another model, same family", "model: نموذج آخر من العائلة نفسها"),
						lc("session", "session: same model, fresh sessions", "session: النموذج نفسه في جلسات جديدة")).guards(),
				f("lazy.reviewers_t2", KindInt, "Reviewers for a T2 change", "المراجعون لتغيير T2", "عدد جلسات المراجعة المستقلة التي يحتاجها تغيير من الدرجة T2").min(1).guards(),
				f("lazy.mutation_min", KindInt, "Planted faults the tests must catch (%)", "الأخطاء المزروعة التي يجب أن تكشفها الاختبارات (%)", "نسبة الأخطاء المزروعة عمدًا التي يجب أن تكشفها الاختبارات، و0 يوقف هذا الفحص").min(0).max(100).guards(),
				f("lazy.max_unseen_merges", KindInt, "Approvals before a checkpoint", "الموافقات قبل نقطة المراجعة", "عدد الموافقات ضمن التفويض التي يمكن أن تتراكم قبل أن ينتظر التشغيل نقطة مراجعة").min(1).guards(),
				f("lazy.tripwires.denials_in_a_row", KindInt, "Denials in a row that stop the run", "الرفض المتتالي الذي يوقف التشغيل", "عدد مرات رفض الحارس المتتالية التي توقف التشغيل حتى يتدخل شخص").min(1).guards(),
				f("lazy.tripwires.denials_total", KindInt, "Denials in one run that stop it", "مرات الرفض في تشغيل واحد التي توقفه", "إجمالي مرات رفض الحارس في تشغيل واحد التي توقفه حتى يتدخل شخص").min(1).guards(),
			}},
		{ID: "guard", Title: T{"Agent guard", "حارس الوكيل"},
			Intro: T{"What the agent may run, and which files it may touch.", "ما يحق للوكيل تشغيله، والملفات التي يحق له لمسها."},
			Fields: []Field{
				f("guard.unknown_command", KindChoice, "A command the guard does not know", "أمر لا يعرفه الحارس", "ماذا يحدث عندما يشغّل الوكيل أمرًا غير معروف: يُسمح به، أو يُسأل عنه، أو يُمنع").
					choices(lc("allow", "allow it", "يُسمح به"), lc("ask", "ask first", "يُسأل أولًا"), lc("deny", "deny it", "يُمنع")).guards(),
				f("guard.allowlist_only", KindBool, "Only listed commands", "الأوامر المدرجة فقط", "يُسمح فقط بالأوامر الموجودة في قائمة السماح").guards(),
				f("guard.network", KindChoice, "Network commands", "أوامر الشبكة", "هل يُسمح للوكيل بأوامر تصل إلى الشبكة، أم يُسأل عنها أولًا").
					choices(lc("allow", "allow them", "يُسمح بها"), lc("ask", "ask first", "يُسأل أولًا")).guards(),
				f("guard.protected_paths", KindList, "Files the agent must not change", "ملفات لا يغيّرها الوكيل", "أنماط ملفات لا يحق للوكيل تعديلها، نمط في كل سطر").guards(),
				f("guard.packs", KindMulti, "Extra rule groups", "مجموعات قواعد إضافية", "قواعد اختيارية لأوامر السحابة والحاويات وقواعد البيانات").
					choices(lc("cloud", "cloud", "السحابة"), lc("containers", "containers", "الحاويات"), lc("database", "database", "قواعد البيانات")).guards(),
				f("guard.require_mcp_pins", KindBool, "Only pinned MCP servers", "خوادم MCP المثبّتة فقط", "يُمنع استدعاء أدوات خوادم MCP التي لم يثبّتها شخص").guards(),
				f("scope.enforcement", KindChoice, "Work outside the plan", "العمل خارج الخطة", "ماذا يحدث عندما تغيّر المهمة ملفات خارج نطاقها: تحذير أو منع").
					choices(lc("warn", "warn", "تحذير"), lc("block", "block", "منع")).guards(),
			}},
		{ID: "limits", Title: T{"Limits and budgets", "الحدود والميزانيات"},
			Intro: T{"How long and how much an agent may try before it stops and asks.", "إلى أي مدى يحاول الوكيل قبل أن يتوقف ويسأل."},
			Fields: []Field{
				f("limits.task_attempts", KindInt, "Tries per task", "المحاولات لكل مهمة", "عدد مرات محاولة المهمة قبل التصعيد إلى شخص").min(1).guards(),
				f("limits.review_rounds", KindInt, "Review rounds", "جولات المراجعة", "عدد جولات المراجعة قبل التصعيد إلى شخص").min(1).guards(),
				f("limits.same_failure_repeats", KindInt, "Same failure in a row", "تكرار الإخفاق نفسه", "عدد مرات تكرار الإخفاق نفسه قبل التوقف").min(1).guards(),
				f("limits.lock_wait_seconds", KindInt, "Seconds to wait for a lock", "ثواني انتظار القفل", "المدة التي ينتظرها أمر حتى ينتهي أمر آخر يغيّر الخزنة").min(1),
				f("limits.lease_minutes", KindInt, "Minutes a task stays held", "دقائق حجز المهمة", "مدة احتفاظ الجلسة بالمهمة دون نشاط").min(1),
				f("limits.checkpoint_minutes", KindInt, "Minutes between checkpoints", "الدقائق بين نقاط الحفظ", "كل كم دقيقة تُحفظ نقطة استئناف للعمل").min(1),
				f("limits.stop_rounds", KindInt, "Feedback rounds when the agent stops", "جولات الملاحظات عند توقف الوكيل", "عدد مرات إعادة فحوص التوقف إلى الوكيل على التوالي").min(1),
				f("budgets.mode", KindChoice, "When a budget runs out", "عند نفاد الميزانية", "ماذا يحدث عند تجاوز ميزانية المهمة: تحذير أو منع").
					choices(lc("warn", "warn", "تحذير"), lc("block", "block the task", "إيقاف المهمة")).guards(),
				f("budgets.minutes", KindInt, "Minutes per task", "الدقائق لكل مهمة", "الدقائق المسموح بها للمهمة منذ بدايتها").min(0).guards(),
				f("budgets.commands", KindInt, "Commands per task", "الأوامر لكل مهمة", "عدد الأوامر وتشغيلات الفحوص المسموح بها للمهمة").min(0).guards(),
				f("budgets.changed_files", KindInt, "Changed files per task", "الملفات المتغيّرة لكل مهمة", "عدد الملفات التي يحق للمهمة تغييرها").min(0).guards(),
				f("budgets.changed_lines", KindInt, "Changed lines per task", "الأسطر المتغيّرة لكل مهمة", "عدد الأسطر التي يحق للمهمة تغييرها").min(0).guards(),
			}},
		{ID: "review", Title: T{"Reviews", "المراجعات"},
			Intro: T{"What a separate reviewer session must look at before a feature counts as reviewed.", "ما يجب أن تنظر فيه جلسة مراجعة مستقلة قبل أن تُعد الميزة مُراجَعة."},
			Fields: []Field{
				f("review.required_lenses", KindMulti, "What every review covers", "ما تغطيه كل مراجعة", "زوايا النظر التي يجب أن تغطيها كل مراجعة لميزة").choices(ch(lenses...)...).guards(),
				f("review.security_globs", KindList, "Files that need a security review", "ملفات تحتاج إلى مراجعة أمنية", "أنماط الملفات التي يتطلب تغييرها مراجعة أمنية").guards(),
				f("review.model", KindText, "Reviewer model", "نموذج المراجع", "اسم النموذج المفضّل للمراجعة (اختياري)"),
				f("review.model_diversity", KindChoice, "Reviewer model must differ", "اختلاف نموذج المراجع", "هل يجب أن يكون نموذج المراجع مختلفًا عن نموذج المنفّذ").
					choices(lc("off", "no", "لا"), lc("warn", "warn", "تحذير"), lc("require", "require", "إلزامي")).guards(),
			}},
		{ID: "git", Title: T{"Git and branches", "Git والفروع"},
			Intro: T{"Which branches are protected, how work is merged, pushed and tagged.", "الفروع المحمية، وكيف يُدمج العمل ويُدفع ويوسم."},
			Fields: []Field{
				f("git.protected_branches", KindList, "Protected branches", "الفروع المحمية", "فروع لا يعمل عليها الوكيل مباشرة؛ auto تعني الفرع الرئيسي المكتشف").guards(),
				f("git.branch_pattern", KindRegex, "Feature branch names", "أسماء فروع الميزات", "النمط الذي يجب أن يطابقه اسم كل فرع ميزة"),
				f("git.remote", KindText, "Remote name", "اسم المستودع البعيد", "المستودع البعيد الذي يُدفع إليه، عادة origin"),
				f("git.push", KindChoice, "Pushing", "الدفع", "متى يدفع AgentReady الفروع: تلقائيًا، أو يدويًا، أو أبدًا").
					choices(lc("auto", "automatic", "تلقائي"), lc("manual", "manual", "يدوي"), lc("never", "never", "أبدًا")),
				f("git.merge.mode", KindChoice, "How features merge", "طريقة دمج الميزات", "دمج محلي بالأمر agentready merge، أو عبر طلبات سحب على GitHub").
					choices(lc("local", "locally", "محليًا"), lc("pr", "pull requests", "طلبات سحب")).guards(),
				f("git.merge.after_merge", KindChoice, "After a merge", "بعد الدمج", "ماذا يحدث لفرع الميزة بعد دمجه: يبقى أو يؤرشف").
					choices(lc("keep", "keep the branch", "إبقاء الفرع"), lc("archive", "archive the branch", "أرشفة الفرع")),
				f("git.tags.phase", KindText, "Phase tag name", "اسم وسم المرحلة", "اسم الوسم عند إغلاق مرحلة؛ {nn} رقم المرحلة"),
				f("git.tags.release", KindRegex, "Release tag pattern", "نمط وسم الإصدار", "النمط الذي يجب أن يطابقه اسم كل وسم إصدار"),
				f("worktrees.location", KindChoice, "Where worktrees go", "مكان أشجار العمل", "مكان أشجار العمل لكل ميزة: داخل المشروع أو بجانبه").
					choices(lc("inside", "inside the project", "داخل المشروع"), lc("sibling", "next to the project", "بجانب المشروع")),
				f("worktrees.cleanup", KindChoice, "Removing worktrees", "إزالة أشجار العمل", "متى تُزال شجرة عمل الميزة: بعد الدمج أو عند الطلب").
					choices(lc("after-merge", "after the merge", "بعد الدمج"), lc("request", "on request", "عند الطلب")),
			}},
		{ID: "commits", Title: T{"Commits", "الإيداعات"},
			Intro: T{"The rules every commit message and commit must follow.", "القواعد التي يتبعها كل إيداع ورسالته."},
			Fields: []Field{
				f("git.commit.style", KindChoice, "Message style", "أسلوب الرسالة", "Conventional Commits، أو نمط خاص بك").
					choices(lc("conventional", "Conventional Commits", "Conventional Commits"), lc("regex", "my own pattern", "نمط خاص")),
				f("git.commit.types", KindList, "Allowed types", "الأنواع المسموح بها", "أنواع الإيداع المسموح بها، مثل feat وfix، نوع في كل سطر"),
				f("git.commit.header_max", KindInt, "Longest first line", "أطول سطر أول", "أقصى عدد من الأحرف في السطر الأول من رسالة الإيداع").min(1),
				f("git.commit.regex", KindRegex, "My own message pattern", "نمط الرسالة الخاص", "النمط الذي يطابقه السطر الأول عند اختيار الأسلوب الخاص"),
				f("git.commit.trailer", KindText, "Reference trailer", "تذييل المرجع", "اسم التذييل الذي يربط الإيداع بالمهمة، مثل Refs"),
				f("git.commit.signoff", KindBool, "Ask for Signed-off-by", "طلب Signed-off-by", "يجب أن يحمل كل إيداع سطر Signed-off-by"),
				f("git.commit.signing", KindChoice, "Signed commits", "الإيداعات الموقّعة", "هل يجب توقيع الإيداعات: لا، أو بأي توقيع، أو بـ ssh، أو بـ gpg").
					choices(lc("off", "not needed", "غير مطلوب"), lc("any", "any signature", "أي توقيع"), lc("ssh", "SSH", "SSH"), lc("gpg", "GPG", "GPG")).guards(),
				f("git.commit.identity.allowed", KindList, "Who may author commits", "من يحق له الإيداع", "الأسماء أو العناوين المسموح لها بالإيداع، مثل *@example.com؛ فارغة تعني الجميع").guards(),
				f("git.commit.identity.committer", KindBool, "Check the committer too", "فحص المودِع أيضًا", "يجب أن يكون المودِع في القائمة أيضًا، لا الكاتب فقط").guards(),
				f("git.commit.atomic.max_files", KindInt, "Most files in one commit", "أقصى عدد ملفات في إيداع", "أقصى عدد من الملفات يغيّرها إيداع واحد؛ 0 دون حد").min(0).guards(),
				f("git.commit.atomic.max_lines", KindInt, "Most lines in one commit", "أقصى عدد أسطر في إيداع", "أقصى عدد من الأسطر المضافة والمحذوفة في إيداع واحد؛ 0 دون حد").min(0).guards(),
				f("git.commit.atomic.ignore", KindList, "Files the size limits skip", "ملفات لا تحسبها الحدود", "ملفات لا تُحسب في حدود حجم الإيداع، مثل ملفات القفل").guards(),
				f("git.commit.atomic.match_types", KindBool, "Docs and test commits stay pure", "إيداعات التوثيق والاختبار نقية", "إيداع docs يغيّر التوثيق فقط، وإيداع test يغيّر الاختبارات فقط").guards(),
			}},
		{ID: "repo", Title: T{"Repository checks", "فحوص المستودع"},
			Intro: T{"Built-in checks of the files in the repository: size, secrets, text rules.", "فحوص مدمجة لملفات المستودع: الحجم والأسرار وقواعد النص."},
			Fields: []Field{
				f("checks.files.max_kb", KindInt, "Largest file (KB)", "أكبر ملف (كيلوبايت)", "أكبر حجم مقبول لملف؛ 0 دون حد").min(0).guards(),
				f("checks.files.forbidden", KindList, "Files that must not be committed", "ملفات يُمنع إيداعها", "أسماء أو أنماط ملفات مرفوضة، مثل المفاتيح الخاصة وملفات .env").guards(),
				f("checks.text.rules", KindMulti, "Text rules", "قواعد النص", "قواعد النص التي تُطبَّق على الملفات").choices(ch(config.TextRules...)...).guards(),
				f("checks.workflows.pin_actions", KindBool, "Pin workflow actions", "تثبيت إجراءات سير العمل", "يجب تثبيت كل إجراء في سير عمل GitHub على تجزئة إيداع كاملة").guards(),
				f("checks.ignore", KindList, "Files the checks skip", "ملفات تتجاوزها الفحوص", "أنماط الملفات التي لا تفحصها فحوص المستودع، مثل الملفات المولَّدة").guards(),
				f("checks.pre_commit", KindMulti, "Checks before each commit", "فحوص قبل كل إيداع", "الفحوص التي يشغّلها خطاف ما قبل الإيداع على الملفات المرحلية").choices(ch(config.CheckGates...)...).guards(),
				f("checks.exceptions", KindObjects, "Excused findings", "نتائج مستثناة", "نتائج مستثناة حتى تاريخ معيّن، لكل منها فحص وملفات وسبب").guards().sub(
					f("check", KindChoice, "Check", "الفحص", "الفحص الذي يُستثنى").choices(ch(config.CheckGates...)...).en("the check it excuses"),
					f("rule", KindText, "Rule (optional)", "القاعدة (اختياري)", "قاعدة واحدة داخل الفحص، أو فارغة لكل القواعد").en("one rule of the check, or empty for all"),
					f("paths", KindList, "Files", "الملفات", "أنماط الملفات المستثناة").en("the files it excuses"),
					f("until", KindText, "Until (YYYY-MM-DD)", "حتى (YYYY-MM-DD)", "آخر يوم ينطبق فيه الاستثناء").en("the last day it applies"),
					f("reason", KindText, "Reason", "السبب", "لماذا يُستثنى").en("why it is excused")),
			}},
		{ID: "docs", Title: T{"Docs and done", "التوثيق والإنجاز"},
			Intro: T{"What documentation must exist and change with the code, and what counts as done.", "ما يجب أن يوجد من توثيق ويتغيّر مع الشيفرة، وما يُعد إنجازًا."},
			Fields: []Field{
				f("docs.globs", KindList, "Where the docs are", "أماكن التوثيق", "أنماط ملفات التوثيق"),
				f("docs.required", KindList, "Docs that must exist", "توثيق يجب وجوده", "ملفات يجب أن توجد وفيها 50 حرفًا على الأقل").guards(),
				f("docs.coupling", KindObjects, "Code that needs a doc change", "شيفرة تحتاج إلى تغيير التوثيق", "أزواج: إذا تغيّر ملف من when يجب أن يتغيّر ملف من need").guards().sub(
					f("when", KindList, "When these change", "عندما تتغيّر هذه", "الملفات التي يستدعي تغييرها تحديث التوثيق").en("files whose change needs a doc change"),
					f("need", KindList, "These must change too", "يجب أن تتغيّر هذه أيضًا", "ملفات التوثيق التي يجب تغييرها").en("the docs that must change too")),
				f("docs.not_needed_trailer", KindText, "Trailer that excuses docs", "تذييل يعفي من التوثيق", "تذييل الإيداع الذي يعفي التغيير من ربط التوثيق، مع سبب").guards(),
				f("docs.changelog.file", KindText, "Changelog file", "ملف سجل التغييرات", "ملف سجل التغييرات الذي يُنتظر فيه إدخال").guards(),
				f("docs.changelog.types", KindList, "Commit types that need a changelog entry", "أنواع إيداع تحتاج إلى إدخال", "أنواع الإيداع التي تحتاج إلى إدخال في سجل التغييرات، مثل feat").guards(),
				f("docs.stale_days", KindInt, "Days before a doc counts as old", "أيام قبل اعتبار التوثيق قديمًا", "عدد الأيام بعد آخر مراجعة لملف توثيق؛ 0 لا يفحص").min(0).guards(),
				f("docs.stale_key", KindText, "Review date field", "حقل تاريخ المراجعة", "اسم الحقل الذي يحمل تاريخ آخر مراجعة في رأس ملف التوثيق"),
				f("dod.placeholders", KindList, "Placeholder text that is not done", "نصوص مؤقتة تعني عدم الإنجاز", "أنماط نصوص تعني أن العمل لم ينته، مثل FIXME").guards(),
				f("dod.forbid_new_skips", KindBool, "No new skipped tests", "لا اختبارات متجاوزة جديدة", "يُمنع إضافة اختبارات متجاوزة جديدة").guards(),
			}},
		{ID: "deps", Title: T{"Dependencies", "الاعتماديات"},
			Intro: T{"Which new packages may be added without asking, and how they are checked.", "الحزم الجديدة التي تُضاف دون سؤال، وكيف تُفحص."},
			Fields: []Field{
				f("deps.preapproved", KindList, "Packages allowed without asking", "حزم مسموحة دون سؤال", "اعتماديات تُضاف دون طلب").guards(),
				f("deps.licences", KindList, "Allowed licences", "التراخيص المسموح بها", "التراخيص المقبولة لاعتمادية جديدة دون طلب، مثل MIT").guards(),
				f("deps.lookalike_protect", KindList, "My own package names", "أسماء حزمي الخاصة", "أسماء حزم المشروع، محمية من الحزم المقلِّدة").guards(),
				f("deps.lookalike_ignore", KindList, "Look-alike names that are fine", "أسماء مشابهة مقبولة", "أسماء تشبه حزمة مشهورة عن قصد ولا تُوقَف").guards(),
				f("deps.advisories", KindList, "Advisory database folders", "مجلدات قاعدة التحذيرات", "نسخ محلية من قاعدة تحذيرات OSV؛ لا ينزّلها AgentReady أبدًا").guards(),
				f("deps.min_release_days", KindInt, "Days a new version must wait", "أيام انتظار الإصدار الجديد", "عدد الأيام التي ينتظرها مدير الحزم قبل تثبيت إصدار جديد؛ 0 لا يفحص").min(0),
				f("deps.vex", KindObjects, "Advisories that do not affect us", "تحذيرات لا تؤثر علينا", "بيانات بأن تحذيرًا لا يؤثر على المشروع، مع السبب").guards().sub(
					f("id", KindText, "Advisory", "التحذير", "معرّف التحذير، مثل GHSA-…").en("the advisory id, such as GHSA-…"),
					f("package", KindText, "Package (optional)", "الحزمة (اختياري)", "الحزمة المعنية، أو فارغة لكل الحزم").en("the package, or empty for all"),
					f("status", KindChoice, "Status", "الحالة", "not_affected أو fixed").choices(ch(config.VEXStatuses...)...).en("not_affected or fixed"),
					f("reason", KindText, "Reason", "السبب", "لماذا لا يؤثر").en("why it does not affect the project")),
			}},
		{ID: "planning", Title: T{"Planning and evidence", "التخطيط والأدلة"},
			Intro: T{"How complete a plan must be, and what a phase must prove.", "مدى اكتمال الخطة المطلوب، وما يجب أن تثبته المرحلة."},
			Fields: []Field{
				f("planning.min_completeness", KindInt, "Plan completeness needed (%)", "اكتمال الخطة المطلوب (%)", "أقل نسبة اكتمال تقبل بها الخطة، من 0 إلى 100").min(0).max(100).guards(),
				f("planning.task_horizon_phases", KindInt, "Phases planned in detail", "المراحل المخططة بالتفصيل", "عدد المراحل القادمة التي تُقسَّم إلى مهام").min(0),
				f("planning.elaboration_approval", KindChoice, "Approving plan details", "الموافقة على تفاصيل الخطة", "هل يحتاج تفصيل الخطة إلى موافقة شخص").
					choices(lc("auto", "automatic", "تلقائي"), lc("human", "needs a person", "يحتاج إلى شخص")),
				f("planning.requirement_style", KindChoice, "Requirement style", "أسلوب المتطلبات", "أسلوب كتابة المتطلبات: rfc2119 (MUST/SHOULD) أو ears").
					choices(ch("rfc2119", "ears")...),
				f("planning.ambiguous_terms", KindList, "Words that make a plan vague", "كلمات تجعل الخطة مبهمة", "كلمات تُضاف إلى قائمة الكلمات المبهمة في تقييم الاكتمال"),
				f("evidence.phase.levels", KindMulti, "Test levels a phase must prove", "مستويات الاختبار المطلوبة للمرحلة", "مستويات الاختبار التي تحتاج إلى فحص ناجح قبل إغلاق المرحلة").choices(ch(config.Levels...)...).guards(),
				f("evidence.phase.environments", KindList, "Environments a phase must prove", "البيئات المطلوبة للمرحلة", "البيئات التي تحتاج إلى فحص ناجح قبل إغلاق المرحلة، مثل linux").guards(),
				f("evidence.trace_notes", KindBool, "Note on each agent commit", "ملاحظة على كل إيداع للوكيل", "تُكتب ملاحظة تتبع على كل إيداع تم في جلسة وكيل"),
				f("evidence.sign", KindBool, "Sign merge evidence", "توقيع أدلة الدمج", "توقيع ملاحظة أدلة كل دمج بالمفتاح الذي أنشأه agentready evidence key"),
			}},
		{ID: "memory", Title: T{"Memory, privacy and tools", "الذاكرة والخصوصية والأدوات"},
			Intro: T{"How much the agent remembers, what stays private, and which tool versions are expected.", "مقدار ما يتذكره الوكيل، وما يبقى خاصًا، وإصدارات الأدوات المتوقعة."},
			Fields: []Field{
				f("memory.budgets.file_lines", KindInt, "Lines per memory file", "الأسطر لكل ملف ذاكرة", "أقصى عدد أسطر في ملف ذاكرة واحد").min(1),
				f("memory.budgets.entry_chars", KindInt, "Characters per memory entry", "الأحرف لكل إدخال", "أقصى عدد أحرف في إدخال ذاكرة واحد").min(1),
				f("memory.budgets.index_lines", KindInt, "Lines in the memory index", "أسطر فهرس الذاكرة", "أقصى عدد أسطر في فهرس الذاكرة").min(1),
				f("memory.context_budget_lines", KindInt, "Lines given to a new session", "الأسطر المعطاة لجلسة جديدة", "عدد الأسطر التي تُعطى للجلسة الجديدة عند بدايتها").min(1),
				f("privacy.public_titles", KindBool, "Titles may be public", "العناوين قد تكون عامة", "يجوز ظهور عناوين المهام والميزات في الأماكن العامة"),
				f("privacy.agents_md", KindChoice, "AGENTS.md file", "ملف AGENTS.md", "كيف يتعامل AgentReady مع ملف AGENTS.md: تلقائيًا، أو كتابة الكتلة دائمًا، أو عدم كتابتها").
					choices(lc("auto", "automatic", "تلقائي"), lc("block", "write the block", "كتابة الكتلة"), lc("skip", "write nothing", "عدم الكتابة")),
				f("env.tools", KindObjects, "Tool versions", "إصدارات الأدوات", "الأدوات وإصداراتها المتوقعة، يفحصها AgentReady").sub(
					f("name", KindText, "Tool", "الأداة", "اسم الأداة، مثل go").en("the tool, such as go"),
					f("version_cmd", KindText, "Version command", "أمر الإصدار", "الأمر الذي يطبع الإصدار، مثل go version").en("the command that prints its version"),
					f("pin", KindText, "Expected version", "الإصدار المتوقع", "الإصدار المتوقع، مثل 1.22").en("the version expected")),
			}},
		{ID: "tools", Title: T{"Agent tools", "أدوات الوكيل"},
			Intro: T{"Connect AgentReady to the coding agents you use. Installing adds its rules to the tool; removing takes them away.",
				"اربط AgentReady بوكلاء البرمجة الذين تستعملهم. التثبيت يضيف قواعده إلى الأداة، والإزالة تحذفها."},
			Fields: []Field{
				{Key: "adapters.installed", Kind: KindAdapters, Label: T{"Agent tools", "أدوات الوكيل"},
					Help: T{"Removing a tool's adapter takes its protections away, so it needs a person at the terminal.",
						"إزالة محوّل أداة تحذف حمايتها، لذلك تحتاج إلى شخص في الطرفية."},
					Covers: []string{"adapters.installed"}},
			}},
		{ID: "project", Title: T{"Project", "المشروع"},
			Intro: T{"The project's name and, in a monorepo, its packages.", "اسم المشروع، وحزمه في المستودع الموحّد."},
			Fields: []Field{
				f("project.name", KindText, "Project name", "اسم المشروع", "اسم المشروع كما يظهر في الصفحات والتقارير"),
				f("project.projects", KindObjects, "Packages", "الحزم", "حزم المستودع الموحّد، لكل منها مفتاح ومسار").sub(
					f("key", KindText, "Key", "المفتاح", "اسم قصير للحزمة").en("a short name for the package"),
					f("path", KindText, "Folder", "المجلد", "مجلد الحزمة نسبة إلى جذر المشروع").en("its folder, from the project root"),
					f("types", KindList, "Types", "الأنواع", "أنواع المشروع في هذه الحزمة").en("its project types")),
			}},
	}
	for i := range secs {
		for j := range secs[i].Fields {
			fill(&secs[i].Fields[j])
		}
	}
	return secs
}

// fill takes the English explanation of a key from the configuration's own description.
func fill(x *Field) {
	if x.Help.EN == "" {
		if d, ok := config.Describe(x.Key); ok {
			x.Help.EN = d
		}
	}
}

// Fixed are the keys the page shows nowhere because no person sets them: the engine writes them.
var Fixed = []string{"schema_version"}

// Keys lists every config key the schema covers.
func Keys() []string {
	var out []string
	for _, s := range Schema() {
		for _, x := range s.Fields {
			if len(x.Covers) > 0 {
				out = append(out, x.Covers...)
				continue
			}
			out = append(out, x.Key)
		}
	}
	return append(out, Fixed...)
}

// GateFields are the settings of one check on the page's check editor.
func GateFields() []Field {
	return []Field{
		f("id", KindText, "Name", "الاسم", "اسم قصير بأحرف صغيرة، مثل build أو unit أو lint").en("a short lower-case name, such as build, unit or lint"),
		f("run", KindText, "Command", "الأمر", "سطر الأمر الذي يشغّله الفحص، مثل go test ./... أو فحص مدمج مثل builtin:secrets").en("the command line the check runs, such as \"go test ./...\", or a built-in check such as builtin:secrets"),
		f("tags", KindMulti, "Test levels", "مستويات الاختبار", "مستويات الاختبار التي يثبتها هذا الفحص").choices(ch(config.Levels...)...).en("the test levels this check proves"),
		f("timeout_seconds", KindInt, "Time limit (seconds)", "المهلة (بالثواني)", "أقصى مدة يعمل فيها الفحص؛ 0 تعني المهلة الافتراضية").min(0).en("the longest the check may run; 0 means the default"),
		f("parser", KindChoice, "Result format", "صيغة النتيجة", "كيف تُقرأ نتائج الاختبارات: none يكتفي بنجاح الأمر").choices(ch("none", "junit", "gotest", "tap")...).en("how test results are read; none only looks at the exit code"),
		f("report", KindText, "Result file", "ملف النتيجة", "ملف النتائج الذي يكتبه الأمر، إن وُجد").en("the result file the command writes, if any"),
		f("environment", KindText, "Environment label", "تسمية البيئة", "اسم البيئة التي يعمل فيها، مثل linux").en("the environment it runs in, such as linux"),
		f("isolated", KindBool, "Run on a fresh copy", "التشغيل على نسخة جديدة", "يعمل الفحص على نسخة نظيفة من المشروع في كل مرة").en("the check runs on a fresh checkout every time"),
		f("paths", KindList, "Only when these files change", "فقط عند تغيّر هذه الملفات", "يعمل الفحص فقط إذا تغيّر ملف يطابق هذه الأنماط؛ فارغة: دائمًا").en("the check runs only when a file these globs match changed; empty: always"),
		f("inputs", KindList, "Files the result depends on", "ملفات تعتمد عليها النتيجة", "تُعاد النتيجة الناجحة ما دامت هذه الملفات لم تتغيّر؛ فارغة: يعمل دائمًا").en("a passing result is reused while these files are unchanged; empty: always runs"),
		f("env", KindList, "Environment variables", "متغيرات البيئة", "متغيرات البيئة للأمر، بصيغة NAME=value في كل سطر").en("environment variables for the command, one NAME=value per line"),
		f("coverage.format", KindChoice, "Coverage format", "صيغة التغطية", "صيغة تقرير تغطية الاختبارات، أو فارغة دون تغطية").choices(lc("", "none", "لا شيء"), lc("gocover", "gocover", "gocover"), lc("lcov", "lcov", "lcov"), lc("cobertura", "cobertura", "cobertura")).en("the coverage report's format, or none"),
		f("coverage.report", KindText, "Coverage file", "ملف التغطية", "ملف تقرير التغطية").en("the coverage report file"),
		f("coverage.min", KindInt, "Lowest coverage (%)", "أقل تغطية (%)", "أقل نسبة تغطية مقبولة").min(0).max(100).en("the lowest coverage accepted"),
		f("coverage.ratchet", KindBool, "Coverage may not drop", "لا تنخفض التغطية", "لا يُسمح بانخفاض التغطية عن آخر قراءة").en("coverage may not drop below the last reading"),
	}
}

// GateProfileNames are the moments a check can run at, in the page's order.
func GateProfileNames() []Choice {
	return []Choice{
		lc("task", "after each task", "بعد كل مهمة"),
		lc("feature", "before a feature is done", "قبل اكتمال الميزة"),
		lc("merge", "before a merge", "قبل الدمج"),
		lc("phase", "at the end of a phase", "في نهاية المرحلة"),
		lc("stop", "when the agent stops", "عند توقف الوكيل"),
		lc("release", "before a release", "قبل الإصدار"),
	}
}

// ChatUse is one form of a chat command, as the page lists it.
type ChatUse struct {
	Form string `json:"form"`
	What T      `json:"what"`
}

// chatArabic are the Arabic explanations of the chat commands' forms; a test keeps them complete.
var chatArabic = map[string]string{
	"/agentready-lazy":                                    "حال الوضع الكسول وما ينتظرك",
	"/agentready-lazy on":                                 "يشغّل الوضع الكسول مع كل إعداد يحتاج إليه",
	"/agentready-lazy off":                                "يوقفه ويعيد إعداداتك السابقة",
	"/agentready-lazy report":                             "ما دُمج نيابة عنك منذ آخر مراجعة لك",
	"/agentready-lazy seen":                               "يسجّل أنك راجعت التقرير",
	"/agentready-status":                                  "حال المشروع وما ينتظرك والخطوة التالية",
	"/agentready-approve":                                 "يعرض ما ينتظر موافقتك",
	"/agentready-approve AR-APR-0001":                     "يعرض بطاقة هذا الطلب، وكتابة الأمر مرة ثانية توافق عليه",
	"/agentready-deny AR-APR-0001 the list is not sorted": "يرفضه ويصل كلامك إلى الوكيل",
	"/agentready-answer":                                  "يعرض أسئلة الوكيل المفتوحة",
	"/agentready-answer 2 no refunds after 30 days":       "يجيب عن السؤال 2",
	"/agentready-stop it deletes the wrong files":         "يوقف كل العمل حالًا، وتلغي الإيقاف أنت من الطرفية",
}

// ChatUses lists every form of every chat command in both languages.
func ChatUses() []ChatUse {
	var out []ChatUse
	for _, c := range chatcmd.Commands {
		for _, u := range c.Uses {
			out = append(out, ChatUse{Form: u.Form, What: T{EN: u.What, AR: chatArabic[u.Form]}})
		}
	}
	return out
}

// ChatHow says what differs from typing the command with its slash, by tool; the tools that are not here take them as
// they are written.
var ChatHow = map[string]T{
	"cursor": {"some versions of Cursor do not run every hook, so an answer may not come", "بعض إصدارات Cursor لا تشغّل كل الخطافات، فقد لا يصل الجواب"},
	"codex":  {"type them without the slash", "اكتبها دون الشرطة المائلة"},
	"copilot": {"the agent passes the answer on; approve, deny and seen are done in your terminal",
		"ينقل الوكيل الجواب إليك، أما approve وdeny وseen فمن الطرفية"},
	"cline": {"on macOS and Linux only", "على macOS وLinux فقط"},
}

// LazyGaps says in both languages why profile lazy is only half on with a configuration.
func LazyGaps(c config.Config) []T {
	out := []T{}
	for _, g := range c.LazyGaps() {
		ar := "لا تتضمن \u2066approval.channels\u2069 القيمة \u2066mandate\u2069"
		if strings.HasPrefix(g, "approval.granularity") {
			ar = "\u2066approval.granularity\u2069 هو \u2066" + c.Approval.Granularity + "\u2069 وليس \u2066phase\u2069"
		}
		out = append(out, T{EN: g, AR: ar})
	}
	return out
}

// ToolText is the Arabic of an adapter's summary and its optional parts, whose English comes from the adapter.
var ToolText = map[string]string{
	"claude-code":     "Claude Code (ملف قواعد ومهارات ووكلاء فرعيون وخطافات وقواعد منع في \u2066.claude/\u2069)",
	"opencode":        "OpenCode (مهارات وأوامر ووكلاء فرعيون في \u2066.opencode/\u2069، وتعليمات وقواعد أذونات في \u2066opencode.json\u2069، وإضافة الحارس المباشر مع الخيار plugin)",
	"cursor":          "Cursor (قاعدة ومهارات ووكلاء فرعيون وأوامر وخطافات في \u2066.cursor/\u2069)",
	"codex":           "Codex CLI (كتلة في \u2066AGENTS.md\u2069 ومهارات، ووكلاء مخصصون وخطافات في \u2066.codex/\u2069 مع الخيارين agents وhooks)",
	"gemini":          "Gemini CLI (كتلة في \u2066GEMINI.md\u2069 ومهارات في \u2066.agents/skills\u2069 وخطافات في \u2066.gemini/settings.json\u2069)",
	"copilot":         "GitHub Copilot (تعليمات ومهارات وخطافات في \u2066.github/\u2069)",
	"cline":           "Cline (قاعدة وخطافات في \u2066.clinerules/\u2069 ومهارات في \u2066.agents/skills\u2069)",
	"windsurf":        "Windsurf (قاعدة دائمة في \u2066.windsurf/rules\u2069 ومهارات في \u2066.agents/skills\u2069)",
	"generic":         "أي أداة تقرأ \u2066AGENTS.md\u2069 (كتلة تعليمات ومهارات في \u2066.agents/skills/\u2069)",
	"opencode:plugin": "إضافة الحارس المباشر في \u2066.opencode/plugins/\u2069: تمرّر استدعاءات الأدوات على الحارس وتشغّل أوامر AgentReady وفحوص التوقف (تُكتب فقط إذا نجح اختبارها الذاتي)",
	"codex:agents":    "وكلاء مخصصون في \u2066.codex/agents/\u2069 (يحمّلهم Codex في مشروع موثوق)",
	"codex:hooks":     "خطافات في \u2066.codex/hooks.json\u2069 تمرّر استدعاءات الأدوات على الحارس (وافق على كل منها في Codex بالأمر \u2066/hooks\u2069)",
}
