package api

// File is a file of a project that LazyDev writes before a service starts.
type File struct {
	// Target is relative to the folder of the service, as the workspace file
	// writes it, and Path is absolute.
	Target string `json:"target"`
	Path   string `json:"path"`
	// Source is the key that says what is in the file.
	Source FileSource `json:"source"`
	State  FileState  `json:"state"`
	// Git says what git does with the file, or "" when it is in no repository or
	// git does not answer.
	Git GitState `json:"git"`
}

// FileSource tells how a file is made.
type FileSource string

const (
	// SourceTemplate fills a model of the whole file, and SourceContent one that
	// is in the workspace file.
	SourceTemplate FileSource = "template"
	SourceContent  FileSource = "content"
	// SourceSet only changes the values of some keys.
	SourceSet FileSource = "set"
	// SourceOriginal: the config of the service does not write the file, and
	// another one did. The next start puts the original back, unless somebody
	// changed the file since.
	SourceOriginal FileSource = "original"
)

// FileState says what became of a file.
type FileState string

const (
	// FileUntouched: it has nothing from LazyDev, because the service never
	// started, the file was already right, or its original was restored.
	FileUntouched FileState = "untouched"
	// FileGenerated: it is as LazyDev wrote it.
	FileGenerated FileState = "generated"
	// FileEdited: somebody changed it since LazyDev first wrote it, and these
	// changes are still there.
	FileEdited FileState = "edited"
	// FileDeleted: somebody removed it after LazyDev wrote it.
	FileDeleted FileState = "deleted"
)

// GitState says what git does with a file.
type GitState string

const (
	// GitTracked: its changes can end up in a commit.
	GitTracked GitState = "tracked"
	// GitHidden: it is tracked, and git was told not to look at its changes, with
	// `git update-index --skip-worktree` or --assume-unchanged.
	GitHidden GitState = "hidden"
	// GitUntracked: git shows it as a new file.
	GitUntracked GitState = "untracked"
	GitIgnored   GitState = "ignored"
)

// ConfigFile is a file with what it receives.
type ConfigFile struct {
	File
	// Template is the absolute path of the model, or "".
	Template string `json:"template"`
	// Values has the keys of set, or the references of the template or of the
	// content. A running value is null when the service does not run or started
	// without it.
	Values []Variable `json:"values"`
	// Content is what a start writes, for a template or a content, or null for
	// set, whose target keeps the rest, and for a file that cannot be written.
	Content *string `json:"content"`
	// Error says why the file cannot be written now. The service cannot start
	// then. It is empty otherwise.
	Error string `json:"error"`
}

// RestoreRequest asks for the content that files had before LazyDev changed
// them.
type RestoreRequest struct {
	// Services may be empty for the whole workspace, with the files that the
	// workspace file does not mention any more.
	Services []string `json:"services,omitempty"`
	// Target chooses one file, as the workspace file writes it.
	Target string `json:"target,omitempty"`
	// Force also restores the files that somebody changed in the meantime. A copy
	// of these changes is kept.
	Force bool `json:"force,omitempty"`
}

// RestoreResult has one entry per file that LazyDev had changed.
type RestoreResult struct {
	Files []RestoredFile `json:"files"`
}

// RestoredFile is what happened to one file.
type RestoredFile struct {
	// Service is the name of the service, or "" when the workspace file does not
	// mention the file any more.
	Service string         `json:"service"`
	Target  string         `json:"target"`
	Path    string         `json:"path"`
	Outcome RestoreOutcome `json:"outcome"`
	// Copy is where the changes that were replaced are, or "".
	Copy string `json:"copy"`
	// Message says why nothing was done, or "".
	Message string `json:"message"`
	// Running tells that the service runs. It writes the file again at its next
	// start.
	Running bool `json:"running"`
}

// RestoreOutcome tells how a restore ended.
type RestoreOutcome string

const (
	// OutcomeRestored: the file has its original content again.
	OutcomeRestored RestoreOutcome = "restored"
	// OutcomeRemoved: the file is gone, because it did not exist before LazyDev.
	OutcomeRemoved RestoreOutcome = "removed"
	// OutcomeEdited: nothing was done, because somebody changed the file. Force
	// restores it anyway.
	OutcomeEdited RestoreOutcome = "edited"
	// OutcomeFailed: see the message.
	OutcomeFailed RestoreOutcome = "failed"
)
