package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/platform"
)

func globalOnly(name string) error {
	return core.M("AR-E0005", "{value}", name, "{name}", "uninstall", "{reason}", "it goes with --global", "{allowed}", "--purge, or --global with "+name)
}

// runUninstallStray takes the hooks out of a project that AgentReady cannot open.
func runUninstallStray(c *Ctx, p *engine.RemovalProject) (any, error) {
	if err := c.HumanChannel("AgentReady cannot open the project " + shown(p.Root) + " (" + p.HooksOnly + "), and its git hooks refuse every commit there. This takes the hooks out and leaves everything else as it is."); err != nil {
		return nil, err
	}
	res, err := p.TakeOut()
	if err != nil {
		return nil, err
	}
	c.Printf("Hooks removed: %s\n", strings.Join(res.HooksRemoved, ", "))
	if len(res.HooksRestored) > 0 {
		c.Printf("Hooks restored: %s\n", strings.Join(res.HooksRestored, ", "))
	}
	c.Printf("%s", hookNotes(res))
	return res, nil
}

// hookNotes is what a removal in one project leaves to the person.
func hookNotes(res *engine.UninstallResult) string {
	var b strings.Builder
	if len(res.HooksKept) > 0 {
		b.WriteString("Somebody had added lines to AgentReady's hooks. They are kept in: " + strings.Join(res.HooksKept, ", ") + "\n")
	}
	if len(res.HooksAside) > 0 {
		b.WriteString("These are hooks of your own that nothing runs any more, because another program put its hook in their place: " + strings.Join(res.HooksAside, ", ") + "\n")
	}
	if res.HooksElsewhere != "" {
		b.WriteString("Git here also runs the hooks in " + res.HooksElsewhere + ", which belong to another project and still call AgentReady. 'git config --unset core.hooksPath' in this project ends that.\n")
	}
	if len(res.ToolFiles) > 0 {
		b.WriteString("These agent tool files still call AgentReady; take its hooks out of them: " + strings.Join(res.ToolFiles, ", ") + "\n")
	}
	if len(res.ManagerCalls) > 0 {
		b.WriteString("These lines of your own files still call AgentReady; take them out: " + strings.Join(res.ManagerCalls, ", ") + "\n")
	}
	return b.String()
}

// runUninstallGlobal removes AgentReady from this computer. Everything is listed before the one question, and work under
// way in any project stops it before that.
func runUninstallGlobal(c *Ctx) (any, error) {
	if c.IO.Cwd == "" {
		if _, err := platform.Getwd(); err != nil { // the folder was deleted, and this command needs none
			c.IO.Cwd, _ = os.UserHomeDir()
		}
	}
	env, err := c.EngineEnv()
	if err != nil {
		return nil, err
	}
	dry := c.Bool("dry-run")
	if !dry {
		if err := c.humanProblem(c.typed()); err != nil {
			return nil, err // before looking for anything: an agent is told so at once
		}
	}
	opt := engine.RemovalOptions{Search: c.List("search"), DeleteKey: c.Bool("delete-key")}
	r, err := engine.PlanRemoval(env, opt)
	if err != nil {
		return nil, err
	}
	if r.Nothing() {
		c.Printf("AgentReady is not on this computer: no project uses it, and no program was found.\n%s", removalNotes(r))
		return r, nil
	}
	plan := removalPlan(r)
	if dry {
		c.Printf("%s\nNothing was changed. Run it without --dry-run to remove all this.\n", plan)
		return r, nil
	}
	blocked := func() error {
		if b := r.Blocked(); len(b) > 0 {
			return core.M("AR-E0123", "{projects}", strings.Join(b, ", "))
		}
		if p := r.StuckProject(); p != nil {
			return core.M("AR-E0130", "{path}", p.Root, "{reason}", p.Stuck, "{do}", p.StuckDo)
		}
		return nil
	}
	if err := blocked(); err != nil {
		return nil, err
	}
	if err := c.HumanChannel(plan); err != nil {
		return nil, err
	}
	if r.DeleteKey && len(r.KeyFiles) > 0 {
		key := filepath.Join(r.UserDir, approval.KeyFile)
		if !c.confirmTyped("Second confirmation: without the key nobody can check the approvals given with it, in any project, and no copy is kept.", key) {
			return nil, core.M("AR-E0125")
		}
	}
	// The question can wait for hours. What is removed is what the person read, or nothing.
	if r, err = engine.PlanRemoval(env, opt); err != nil {
		return nil, err
	}
	if err := blocked(); err != nil {
		return nil, err
	}
	if removalPlan(r) != plan {
		return nil, core.M("AR-E0129")
	}
	err = r.Run()
	done := 0
	for _, p := range r.Projects {
		if p.Done {
			done++
		}
	}
	if err != nil && core.As(err).Code == "AR-E0124" {
		c.Printf("Taken out of %s; the program is still here.\n", count(done, "project"))
		return r, err
	}
	if len(r.Locked) > 0 {
		c.Printf("AgentReady is taken out of %s. One step is left for you, because it needs administrator rights:\n", count(done, "project"))
		for _, p := range r.Locked {
			c.Printf("  sudo rm %s\n", core.ShellArg(p))
		}
	} else {
		c.Printf("AgentReady is removed from this computer: %s, %s.\n", count(done, "project"), count(len(r.Programs)-failedPrograms(r), "program file"))
	}
	if done > 0 {
		c.Printf("Each project keeps your files and its .agentready folder.\n")
	}
	if len(r.KeyFiles) > 0 && !r.DeleteKey {
		c.Printf("Your approval key stays in %s. If you install AgentReady again, 'agentready init' in a project goes on where it was, and 'agentready adapter install' connects your agent tool again.\n", shown(r.UserDir))
	}
	if len(r.SetAside) > 0 {
		c.Printf("Windows does not delete a program that is still in use, so its file was moved out of the way. Nothing uses it any more once this window and your agent tools are closed, and you can delete it then:\n  %s\n", strings.Join(r.SetAside, "\n  "))
	}
	for _, p := range r.Projects {
		if p.Result == nil {
			continue
		}
		told := *p.Result // but not again what is named below, for all projects
		told.ManagerCalls = nil
		told.ToolFiles = slices.DeleteFunc(slices.Clone(told.ToolFiles), func(t string) bool {
			start := filepath.Join(p.Root, filepath.FromSlash(t)) + " "
			return slices.ContainsFunc(r.ByHand, func(l string) bool { return strings.HasPrefix(l, start) })
		})
		notes := hookNotes(&told)
		if len(p.Result.FilesKept) > 0 {
			notes += "These agent tool files had changes of yours. Copies are in .agentready/state/backups/adapters: " + strings.Join(p.Result.FilesKept, ", ") + "\n"
		}
		if notes != "" {
			c.Printf("\nIn %s:\n  %s\n", shown(p.Root), strings.ReplaceAll(strings.TrimSpace(notes), "\n", "\n  "))
		}
	}
	c.Printf("%s", removalLeft(r))
	return r, err
}

func failedPrograms(r *engine.Removal) int {
	n := 0
	for _, p := range r.Programs {
		for _, f := range r.Failed {
			if strings.HasPrefix(f, p+" (") {
				n++
			}
		}
	}
	return n
}

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return itoaCLI(n) + " " + what + "s"
}

// shown writes a path so that its name cannot pass for another line of the list, or for something the terminal obeys.
func shown(p string) string {
	if strings.ContainsFunc(p, unicode.IsControl) || !utf8.ValidString(p) {
		return strconv.Quote(p)
	}
	return p
}

func listOf(b *strings.Builder, title string, lines []string) {
	if len(lines) > 0 {
		b.WriteString("\n" + title + "\n")
		for _, l := range lines {
			b.WriteString("  " + shown(l) + "\n")
		}
	}
}

// removalPlan is what the person reads before they decide.
func removalPlan(r *engine.Removal) string {
	var b strings.Builder
	b.WriteString("This removes AgentReady from this computer.\n")
	var projects []string
	for _, p := range r.Projects {
		l := shown(p.Root)
		if p.HooksOnly != "" {
			l += "  (only its git hooks, because AgentReady cannot open the project: " + p.HooksOnly + ")"
		}
		if len(p.Blockers) > 0 {
			l += "  (work under way: " + strings.Join(p.Blockers, "; ") + ")"
		}
		if p.Stuck != "" {
			l += "  (stops the removal: " + p.Stuck + ")"
		}
		projects = append(projects, l)
	}
	for _, s := range r.Searched {
		b.WriteString("Looked in " + shown(s.Folder) + ": " + count(s.Projects, "project") + " found.\n")
		listOf(&b, "Git does not look into these folders there, so nobody can tell whether they use AgentReady:", s.Unsure)
	}
	listOf(&b, "Taken out of these projects (git hooks and agent tool files; your files and the .agentready folder stay):", projects)
	// The one mistake that hurts: a project nobody knows of keeps hooks that refuse every commit.
	b.WriteString("\nIs one of your projects missing here? That can be one you set up with a version before 1.1.0 and did not use since, or a copy of a project's folder. " +
		"Git would refuse every commit in it afterwards. If so, type no code here and run this instead:\n  agentready uninstall --global --search <the folder that holds your projects>\n")
	listOf(&b, "Deleted:", append(append([]string{}, r.Programs...), r.Leftovers...))
	if len(r.Records) > 0 {
		listOf(&b, "Deleted, too:", []string{"AgentReady's notes about the installer and your projects, in " + r.UserDir})
	}
	var paths []string
	for _, p := range r.Path {
		where := "the PATH of your Windows account"
		if p.File != "" {
			where = "PATH, in " + p.File
		}
		paths = append(paths, p.Folder+" from "+where)
	}
	listOf(&b, "Taken off PATH:", paths)
	if r.DeleteKey {
		listOf(&b, "Deleted, because you asked for it:", r.KeyFiles)
	} else {
		listOf(&b, "Stays, with your approval key (--delete-key deletes it):", r.KeyFiles)
	}
	b.WriteString(removalNotes(r))
	if len(r.NotFound) > 0 {
		listOf(&b, "Projects that are not there any more, or cannot be read. If one was moved, or is on a drive that is not connected, its git hooks still need AgentReady; --search <folder> finds it:", atMost(r.NotFound, 5))
	}
	return b.String()
}

func atMost(list []string, n int) []string {
	if len(list) <= n {
		return list
	}
	return append(append([]string{}, list[:n]...), "and "+itoaCLI(len(list)-n)+" more")
}

// removalLeft is the same for after the removal, when the program is gone.
func removalLeft(r *engine.Removal) string {
	var b strings.Builder
	b.WriteString(removalNotes(r))
	if len(r.NotFound) > 0 {
		listOf(&b, "Projects that were not there. If one turns up again and git refuses to commit in it, install AgentReady again and run 'agentready uninstall' in it:", atMost(r.NotFound, 5))
	}
	return b.String()
}

// removalNotes is what stays or is left to the person.
func removalNotes(r *engine.Removal) string {
	var b strings.Builder
	var kept []string
	for _, p := range r.PathKept {
		if l := p.Folder + ": " + p.Why; !slices.Contains(kept, l) { // several startup files name one folder
			kept = append(kept, l)
		}
	}
	listOf(&b, "Stays on PATH:", kept)
	listOf(&b, "Another copy, which this does not delete:", r.ProgramsBy)
	var locked []string
	for _, p := range r.Locked {
		locked = append(locked, p+" is in a folder that only an administrator can change: delete it with 'sudo rm "+core.ShellArg(p)+"'")
	}
	listOf(&b, "Left to you:", append(locked, r.ByHand...))
	return b.String()
}
