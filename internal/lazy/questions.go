package lazy

// Topic is what a question is about. The ambiguity hunter tags each question; the tag, not the wording, decides
// whether work may go on with the recommended answer.
type Topic string

const (
	TopicDataModel Topic = "data-model" // what is stored and how it relates
	TopicMoney     Topic = "money"
	TopicSecurity  Topic = "security" // who may see or do what
	TopicPrivacy   Topic = "privacy"
	TopicExternal  Topic = "external" // a third-party service, an email to real people, a public API
	TopicLegal     Topic = "legal"
	TopicBehaviour Topic = "behaviour" // what happens when the person does something
	TopicCopy      Topic = "copy"      // words on screen
	TopicVisual    Topic = "visual"    // layout, colours
	TopicTech      Topic = "tech"      // a library or a technique with no visible effect
)

// Question is one open question of the plan.
type Question struct {
	ID          string
	Topic       Topic
	Recommended string   // the answer applied if work goes on; empty: there is no safe default
	Tasks       []string // the tasks whose work depends on the answer
	DuringBuild bool     // raised while building; false: raised in the kickoff interview
}

// Handling says what happens while the question waits.
type Handling struct {
	Blocks  []string // tasks parked until the person answers
	Default bool     // work goes on with the recommended answer; an answer that differs later opens a change task
	Why     string
}

// Handle decides whether a question stops its tasks. Kickoff questions are always asked. During the build, answers
// that are expensive or unsafe to change later (stored data, money, security, privacy, third parties, the law)
// wait; the rest go on with the recommendation.
func Handle(q Question) Handling {
	switch {
	case !q.DuringBuild:
		// The kickoff interview asks everything, as many rounds as it takes: the person answers before any work
		// depends on it, so nothing is assumed silently.
		return Handling{Blocks: q.Tasks, Why: "asked in the kickoff interview, before work starts"}
	case q.Recommended == "":
		return Handling{Blocks: q.Tasks, Why: "there is no safe default to go on with"}
	case q.Topic == TopicDataModel || q.Topic == TopicMoney || q.Topic == TopicSecurity || q.Topic == TopicPrivacy ||
		q.Topic == TopicExternal || q.Topic == TopicLegal:
		return Handling{Blocks: q.Tasks, Why: "changing this answer later would be costly or unsafe (" + string(q.Topic) + ")"}
	default:
		return Handling{Default: true, Why: "work goes on with the recommended answer; a different answer later becomes a small change"}
	}
}
