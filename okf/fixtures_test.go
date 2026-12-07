package okf

// Names and fragments the test fixtures share: every test file of the
// package may use them, and no fixture literal repeats them.
const (
	// Bundle file names.
	indexName   = "index.md"
	logName     = "log.md"
	aName       = "a.md"
	bName       = "b.md"
	cName       = "c.md"
	dName       = "d.md"
	sName       = "s.md"
	uName       = "u.md"
	readmeName  = "README.md"
	txtName     = "a.txt"
	escapesName = "../a.txt"
	envExPath   = "assets/.env.example"

	// Concept ids and link targets.
	tasksA      = "tasks/a"
	tasksB      = "tasks/b"
	tasksC      = "tasks/c"
	tName       = "t.md"
	servicesDir = "services"
	chatPath    = "services/chat"
	joyLink     = "services/joy"
	joyPath     = "services/joy.md"
	joyName     = "joy.md"
	pctName     = "my%20concept.md"
	rolloutPath = "scripts/rollout.sh"

	// Types, skills and headings.
	skillDeploy   = "deploy"
	deployCap     = "Deploy"
	playbookType  = "Playbook"
	headingTitle  = "Title"
	noFrontmatter = "no frontmatter"
	descRequired  = "a description is required"
	wantAbsent    = "absent"

	// The wants of the skill-folder path checks.
	reasonEmpty      = "empty"
	reasonEscapes    = "escapes"
	reasonNormalForm = "normal form"
	reasonControl    = "control character"
	reasonNotText    = "not text"
	reasonSymlink    = "symbolic link"

	// Frontmatter fragments and MIME types.
	fmOpen       = "---\n"
	fmCRLF       = "---\r\n"
	fmBadType    = "---\ntype: [oops\n---\n"
	fmTypeX      = "type: x\n"
	fmTypeXDoc   = "---\ntype: x\n---\n"
	skillPathS   = "s/SKILL.md"
	mimeMarkdown = "text/markdown"
	mimePlain    = "text/plain"

	// Rule ids and finding keys named more than twice.
	ruleW006      = "OKF-W006"
	ruleW007      = "OKF-W007"
	ruleW008      = "OKF-W008"
	ruleI001      = "OKF-I001"
	ruleI002      = "OKF-I002"
	ruleCapsaW004 = "CAPSA-W004"
	findIndexI008 = "index.md:0:OKF-I008"
	findIndexW020 = "index.md:2:OKF-W020"
	findUE001     = "u.md:2:OKF-E001"
	findCI001     = "c.md:2:OKF-I001"
	findCI002     = "c.md:2:OKF-I002"
	findCI003     = "c.md:1:OKF-I003"
	findAI007     = "a.md:11:OKF-I007"
	findI013      = ":0:OKF-I013"
	taskBlocked   = "blocked"
	logBody       = "# Log\n"
	fixAddDesc    = "a.md: add description from the first prose line"
	fixAddTitle   = "a.md: add title from the first heading"
)
