package project

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/lk16/box/internal/config"
	"github.com/lk16/box/internal/fail"
	"github.com/lk16/box/internal/system"
)

// localPath is one file holding this machine's own paths, and why it must stay uncommitted.
type localPath struct {
	name string
	help string
}

// localPaths are what box writes that holds one machine's own files, in the order gen writes them.
var localPaths = []localPath{
	{config.MountsFile, config.MountsIgnoredHelp},
	{config.ReposFile, config.ReposIgnoredHelp},
}

// LocalPathNames lists the files box refuses to run while git could commit them.
func LocalPathNames() []string {
	names := make([]string, 0, len(localPaths))
	for _, path := range localPaths {
		names = append(names, path.name)
	}
	return names
}

// IsGitRepository says whether git reads this directory as a working tree, which sbx --clone needs.
func IsGitRepository(runner system.Runner, directory string) bool {
	return system.Succeeds(runner, Git(directory, "rev-parse", "--git-dir"))
}

// hasCommits says whether HEAD names a commit, which a repository nobody has committed to does not.
func hasCommits(runner system.Runner, directory string) bool {
	return system.Succeeds(runner, Git(directory, "rev-parse", "--verify", "HEAD"))
}

// RequireGitRepository refuses to run where sbx create --clone would have nothing to clone.
func RequireGitRepository(runner system.Runner, directory string) error {
	if !IsGitRepository(runner, directory) {
		return fail.Errorf("%s", config.NotARepositoryHelp)
	}
	if !hasCommits(runner, directory) {
		return fail.Errorf("%s", config.NoCommitsHelp)
	}
	return nil
}

// IsGitIgnored asks git whether a path is ignored; check-ignore exits 0 only when it is.
func IsGitIgnored(runner system.Runner, directory, relativePath string) bool {
	return system.Succeeds(runner, Git(directory, "check-ignore", "-q", relativePath))
}

// RequireIgnoredLocalPaths refuses to run while anything holding this machine's files could be committed.
func RequireIgnoredLocalPaths(runner system.Runner, directory, scope string) error {
	for _, local := range localPaths {
		if _, err := os.Stat(filepath.Join(directory, local.name)); err != nil {
			continue
		}
		if IsGitIgnored(runner, directory, local.name) {
			continue
		}
		return fail.Errorf("%s%s", scope, local.help)
	}
	return nil
}

// MissingBinaries names the commands PATH does not have, in the order box would need them.
func MissingBinaries(names []string) []string {
	var missing []string
	for _, name := range names {
		if !system.OnPath(name) {
			missing = append(missing, name)
		}
	}
	return missing
}

// RequireBinaries refuses to run without the commands box shells out to, rather than at the first one.
func RequireBinaries() error {
	missing := MissingBinaries(config.RequiredBinaries)
	if len(missing) == 0 {
		return nil
	}
	return fail.Errorf(config.MissingBinariesHelp, strings.Join(missing, ", "))
}

// SbxVersionCommand asks sbx for its version, whose line names the release box is talking to.
var SbxVersionCommand = []string{"sbx", "version"}

// releaseNumber is the release in what sbx version prints: "sbx version: v0.38.0 <commit>".
var releaseNumber = regexp.MustCompile(`v?(\d+)\.(\d+)\.(\d+)`)

// ParseSbxVersion pulls the release out of sbx version's line, or nothing when it holds none.
func ParseSbxVersion(printed string) []int {
	match := releaseNumber.FindStringSubmatch(printed)
	if match == nil {
		return nil
	}
	found := make([]int, 0, 3)
	for _, part := range match[1:] {
		number, _ := strconv.Atoi(part)
		found = append(found, number)
	}
	return found
}

// ToVersion spells a version the way a release is named, so a message can compare two of them.
func ToVersion(version []int) string {
	parts := make([]string, 0, len(version))
	for _, number := range version {
		parts = append(parts, strconv.Itoa(number))
	}
	return strings.Join(parts, ".")
}

// RequireSupportedSbx refuses an sbx older than the release box's kits and commands are written against.
func RequireSupportedSbx(runner system.Runner) error {
	// No sbx means nothing to read, and the commands that need it reject its absence themselves.
	if !system.OnPath("sbx") {
		return nil
	}
	found := ParseSbxVersion(system.Capture(runner, SbxVersionCommand))
	// A line box cannot read is no evidence of an old sbx, so it must not stop a working command.
	if len(found) == 0 || slices.Compare(found, config.SbxMinimum) >= 0 {
		return nil
	}
	return fail.Errorf(config.SbxTooOldHelp, ToVersion(found), ToVersion(config.SbxMinimum))
}

// DiagnoseCommand asks sbx for the JSON of every check it runs on this host.
var DiagnoseCommand = []string{"sbx", "diagnose", "--json"}

// diagnoseCheck is one of the checks sbx diagnose runs, and what it found.
type diagnoseCheck struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

// diagnoseReport is the part of sbx diagnose's JSON box reads.
type diagnoseReport struct {
	Checks []diagnoseCheck `json:"checks"`
}

// parseDiagnose reads sbx diagnose's report, or says sbx printed nothing box can read.
func parseDiagnose(printed string) (diagnoseReport, bool) {
	var report diagnoseReport
	if err := json.Unmarshal([]byte(printed), &report); err != nil {
		return report, false
	}
	// A report box can read lists the checks sbx ran, even where that list is empty.
	return report, report.Checks != nil
}

// failedCheck quotes what one check found, or nothing where it passed, had nothing to look at or is absent.
func failedCheck(printed, name, unexplained string) string {
	report, readable := parseDiagnose(printed)
	if !readable {
		return ""
	}
	for _, check := range report.Checks {
		if check.Name != name || check.Status == config.CheckPassed || check.Status == config.CheckSkipped {
			continue
		}
		if check.Message == "" {
			return unexplained
		}
		return check.Message
	}
	return ""
}

// ParseVersionMismatch pulls a failed version check's message out of diagnose JSON, or nothing.
func ParseVersionMismatch(printed string) string {
	return failedCheck(printed, config.VersionMatchCheck, "sbx did not say which versions")
}

// ParseFailedAuthentication pulls a failed authentication check's message out of diagnose JSON, or nothing.
func ParseFailedAuthentication(printed string) string {
	return failedCheck(printed, config.AuthenticationCheck, "sbx did not say why")
}

// RequireHealthySbx reads one diagnose report, and refuses to run on what it says or on its absence.
func RequireHealthySbx(runner system.Runner) error {
	// No sbx means nothing to diagnose, and the commands that need it reject its absence themselves.
	if !system.OnPath("sbx") {
		return nil
	}
	// A client waiting on the OS keychain for the Docker login never answers, so the wait is bounded.
	result := runner.Timed(DiagnoseCommand, config.DiagnoseTimeout)
	// A report that cannot be read is no evidence that anything passed, whatever sbx exited with.
	if _, readable := parseDiagnose(result.Stdout); !readable {
		return unreadableDiagnose(result)
	}
	if mismatch := ParseVersionMismatch(result.Stdout); mismatch != "" {
		return fail.Errorf(config.VersionMismatchHelp, mismatch)
	}
	if refused := ParseFailedAuthentication(result.Stdout); refused != "" {
		return fail.Errorf(config.NotAuthenticatedHelp, refused)
	}
	return nil
}

// unreadableDiagnose tells a deadline box ran out of from an sbx that answered something else.
func unreadableDiagnose(result system.Result) error {
	// Timed kills what outlives the deadline, and a killed command leaves no answer behind.
	if result.Code == system.NotRun {
		return fail.Errorf(config.DiagnoseTimeoutHelp, int(config.DiagnoseTimeout.Seconds()))
	}
	return fail.Errorf(config.DiagnoseUnreadableHelp, saidOnStderr(result.Stderr))
}

// saidOnStderr quotes sbx's first line of complaint, so output box cannot read still says something.
func saidOnStderr(stderr string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(stderr), "\n")
	if first == "" {
		return ""
	}
	return "\nsbx said: " + first
}

// RequireConfigFile sends a project with no box setup at all to the command that writes one.
func RequireConfigFile(workingDirectory string) error {
	if config.IsFile(filepath.Join(workingDirectory, config.ConfigFile)) {
		return nil
	}
	return fail.Errorf("%s", config.NoConfigHelp)
}

// RequireSettings rejects settings whose default would be a silent risk rather than a convenience.
func RequireSettings(settings config.Config) error {
	if settings.Kit == "" {
		return fail.Errorf("%s", config.KitHelp)
	}
	// A kit that is not on disk is a reference sbx resolves itself, and sbx reads a file as a zip artifact.
	if config.IsFile(config.ResolvePath(settings.Kit)) {
		return fail.Errorf("%s", config.KitFileHelp)
	}
	for _, member := range settings.Members {
		if config.IsFile(config.ResolvePath(member.Kit)) {
			return fail.Errorf("%s: %s", member.Member.Name, config.KitFileHelp)
		}
	}
	if settings.Model == "" {
		return fail.Errorf("%s", config.ModelHelp)
	}
	return nil
}
