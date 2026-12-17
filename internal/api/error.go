package api

// Error is the answer of the daemon when a request fails as a whole. The
// daemon returns it and the client gives it back unchanged.
type Error struct {
	Code    ErrorCode `json:"code"`
	Message string    `json:"message"`
	// Problems lists the mistakes of the file for CodeInvalidWorkspace, and the
	// places that need a variable for CodeMissingVariable.
	Problems []Problem `json:"problems,omitempty"`
	// Workspace is the id of the one that was refused, for CodeInvalidWorkspace.
	// It is in the list all the same.
	Workspace string `json:"workspace,omitempty"`
}

func (e *Error) Error() string { return e.Message }

// ErrorResponse is the body that carries an Error.
type ErrorResponse struct {
	Error *Error `json:"error"`
}

// Problem is one mistake in a workspace file.
type Problem struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Column  int    `json:"column"`
	Message string `json:"message"`
	// IncludedBy has the places that include this file, the nearest first. It is
	// empty when the mistake is in the file of the workspace itself.
	IncludedBy []Place `json:"included_by"`
}

// Place is a position in a workspace file.
type Place struct {
	File   string `json:"file"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
}

// ErrorCode is the stable name of an error, for clients that react to it.
type ErrorCode string

const (
	CodeBadRequest        ErrorCode = "bad_request"
	CodeWorkspaceNotFound ErrorCode = "workspace_not_found"
	CodeAmbiguousName     ErrorCode = "ambiguous_name"
	CodeServiceNotFound   ErrorCode = "service_not_found"
	CodeModeNotFound      ErrorCode = "mode_not_found"
	CodeConfigNotFound    ErrorCode = "config_not_found"
	CodePresetNotFound    ErrorCode = "preset_not_found"
	CodeInvalidWorkspace  ErrorCode = "invalid_workspace"
	CodeMissingVariable   ErrorCode = "missing_variable"
	CodeStopping          ErrorCode = "daemon_stopping"
	CodeAlreadySeeded     ErrorCode = "already_seeded"
	CodeInternal          ErrorCode = "internal"
)
