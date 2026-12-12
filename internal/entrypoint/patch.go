/*
Copyright 2026 The switchyard Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package entrypoint

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// ErrPatchTooLarge means the diff exceeds the size cap.
var ErrPatchTooLarge = errors.New("patch exceeds the size cap")

// Patch returns the binary diff of the workspace against commit, including new
// files, as "git add -A && git diff --cached --binary <commit>" would.
//
// The workspace's own .git is untrusted: the agent could have added filter
// drivers, an fsmonitor command or hooks to its config, and any git command run
// there would execute them. So Patch never runs git in that repository. It
// creates a fresh git directory under scratch, whose only link to the workspace
// is an objects alternate (plain object reads, no config), and runs git with no
// system or global config. Call it only after the CLI's process group is gone,
// so nothing can change the fresh directory while it is in use.
func Patch(ctx context.Context, gitBin, workspace, commit, scratch string, maxBytes int64) ([]byte, error) {
	dir, err := os.MkdirTemp(scratch, "patch-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	gitDir := filepath.Join(dir, "git")
	run := func(stdout io.Writer, args ...string) error {
		cmd := exec.CommandContext(ctx, gitBin, args...)
		cmd.Env = []string{
			"HOME=" + dir,
			"PATH=" + os.Getenv("PATH"),
			"GIT_CONFIG_NOSYSTEM=1",
			"GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_DIR=" + gitDir,
			"GIT_WORK_TREE=" + workspace,
			"GIT_INDEX_FILE=" + filepath.Join(dir, "index"),
			"GIT_OPTIONAL_LOCKS=0",
		}
		cmd.Dir = dir // outside the workspace, so git never discovers the workspace repo
		var stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = stdout, &stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
		}
		return nil
	}
	safe := []string{
		"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false",
		"-c", "diff.external=", "-c", "core.attributesFile=/dev/null",
	}
	if err := run(io.Discard, "init", "--quiet"); err != nil {
		return nil, err
	}
	alternates := filepath.Join(gitDir, "objects", "info", "alternates")
	if err := os.WriteFile(alternates, []byte(filepath.Join(workspace, ".git", "objects")+"\n"), 0o600); err != nil {
		return nil, err
	}
	steps := [][]string{
		append(append([]string{}, safe...), "read-tree", commit),
		append(append([]string{}, safe...), "add", "--all"),
	}
	for _, args := range steps {
		if err := run(io.Discard, args...); err != nil {
			return nil, err
		}
	}
	var out bytes.Buffer
	diff := append(append([]string{}, safe...),
		"diff", "--cached", "--binary", "--no-ext-diff", "--no-textconv", "--no-color", commit)
	if err := run(&out, diff...); err != nil {
		return nil, err
	}
	if int64(out.Len()) > maxBytes {
		return nil, fmt.Errorf("%w: %d bytes, cap %d", ErrPatchTooLarge, out.Len(), maxBytes)
	}
	return out.Bytes(), nil
}
