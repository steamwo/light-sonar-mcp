package apperr

import "fmt"

const (
	CodeSonarConfigMissing       = "SONAR_CONFIG_MISSING"
	CodeProjectKeyNotFound       = "PROJECT_KEY_NOT_FOUND"
	CodeWorkspaceNotGitRepo      = "WORKSPACE_NOT_GIT_REPO"
	CodeGitBranchNotFound        = "GIT_BRANCH_NOT_FOUND"
	CodeCurrentBranchNotAnalyzed = "CURRENT_BRANCH_NOT_ANALYZED"
	CodeNoAnalyzedBranch         = "NO_ANALYZED_BRANCH"
	CodeProjectNotFoundForbidden = "PROJECT_NOT_FOUND_OR_FORBIDDEN"
	CodeSonarUnauthorized        = "SONAR_UNAUTHORIZED"
	CodeSonarUnavailable         = "SONAR_UNAVAILABLE"
	CodeFindingNotFound          = "FINDING_NOT_FOUND"
	CodeSonarAPIError            = "SONAR_API_ERROR"
	CodeUnsupportedSonarVersion  = "UNSUPPORTED_SONAR_VERSION"
	CodeInvalidArgument          = "INVALID_ARGUMENT"
)

type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
	Cause   error  `json:"-"`
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Hint != "" {
		return fmt.Sprintf("%s: %s (hint: %s)", e.Code, e.Message, e.Hint)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *Error) Unwrap() error { return e.Cause }

func New(code, message string) *Error {
	return &Error{Code: code, Message: message}
}

func Wrap(code, message string, cause error) *Error {
	return &Error{Code: code, Message: message, Cause: cause}
}

func WithHint(err *Error, hint string) *Error {
	err.Hint = hint
	return err
}
