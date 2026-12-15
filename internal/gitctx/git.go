package gitctx

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/steamwo/light-sonar-mcp/internal/apperr"
)

type Context struct {
	Root         string
	Branch       string
	DetachedHead bool
}

func Discover(workspace string) (Context, error) {
	start := strings.TrimSpace(workspace)
	if start == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return Context{}, apperr.Wrap(apperr.CodeWorkspaceNotGitRepo, "cannot determine current working directory", err)
		}
		start = cwd
	}
	abs, err := filepath.Abs(start)
	if err != nil {
		return Context{}, apperr.Wrap(apperr.CodeWorkspaceNotGitRepo, "cannot resolve workspace path", err)
	}

	rootOut, err := exec.Command("git", "-C", abs, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return Context{}, apperr.WithHint(
			apperr.Wrap(apperr.CodeWorkspaceNotGitRepo, "workspace is not inside a Git repository", err),
			"Pass the repository workspace path to the tool.",
		)
	}
	root := strings.TrimSpace(string(rootOut))

	branchOut, err := exec.Command("git", "-C", root, "symbolic-ref", "--quiet", "--short", "HEAD").Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return Context{Root: root, DetachedHead: true}, nil
		}
		return Context{}, apperr.Wrap(apperr.CodeGitBranchNotFound, "cannot determine current Git branch", err)
	}
	return Context{Root: root, Branch: strings.TrimSpace(string(branchOut))}, nil
}
