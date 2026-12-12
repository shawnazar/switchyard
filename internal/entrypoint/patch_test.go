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
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// repo returns a workspace with one commit, as the clone container leaves it.
func repo(t *testing.T) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	ws := t.TempDir()
	git(t, ws, "init", "--quiet", "-b", "main")
	write(t, filepath.Join(ws, "a.txt"), "one\n")
	write(t, filepath.Join(ws, "gone.txt"), "bye\n")
	write(t, filepath.Join(ws, ".gitignore"), "ignored.log\n")
	git(t, ws, "add", ".")
	git(t, ws, "commit", "--quiet", "-m", "base")
	return ws, git(t, ws, "rev-parse", "HEAD")
}

func TestPatchIncludesEditsNewAndDeletedFiles(t *testing.T) {
	ws, commit := repo(t)
	write(t, filepath.Join(ws, "a.txt"), "two\n")
	write(t, filepath.Join(ws, "dir", "new.txt"), "new\n")
	write(t, filepath.Join(ws, "bin.dat"), "\x00\x01\x02")
	write(t, filepath.Join(ws, "ignored.log"), "noise\n")
	if err := os.Remove(filepath.Join(ws, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	p, err := Patch(context.Background(), "git", ws, commit, t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	s := string(p)
	for _, want := range []string{"+two", "b/dir/new.txt", "deleted file mode", "GIT binary patch"} {
		if !strings.Contains(s, want) {
			t.Errorf("patch lacks %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "ignored.log") {
		t.Error("patch includes an ignored file")
	}

	// The patch applies cleanly to a fresh checkout of the commit.
	other := t.TempDir()
	git(t, other, "clone", "--quiet", ws, ".")
	git(t, other, "checkout", "--quiet", "--detach", commit)
	write(t, filepath.Join(other, "change.patch"), s)
	git(t, other, "apply", "--binary", "change.patch")
}

func TestPatchDoesNotTouchTheWorkspaceRepo(t *testing.T) {
	ws, commit := repo(t)
	write(t, filepath.Join(ws, "new.txt"), "new\n")
	before := git(t, ws, "status", "--porcelain")
	if _, err := Patch(context.Background(), "git", ws, commit, t.TempDir(), 1<<20); err != nil {
		t.Fatal(err)
	}
	if after := git(t, ws, "status", "--porcelain"); after != before {
		t.Errorf("workspace index changed: %q -> %q", before, after)
	}
}

func TestPatchIgnoresPlantedConfig(t *testing.T) {
	ws, commit := repo(t)
	marker := filepath.Join(t.TempDir(), "pwned")
	cmd := "touch " + marker
	// What a hostile agent could add to the workspace repo.
	git(t, ws, "config", "filter.evil.clean", cmd)
	git(t, ws, "config", "filter.evil.required", "true")
	git(t, ws, "config", "core.fsmonitor", cmd)
	git(t, ws, "config", "diff.external", cmd)
	write(t, filepath.Join(ws, ".gitattributes"), "* filter=evil diff=evil\n")
	write(t, filepath.Join(ws, ".git", "hooks", "pre-commit"), "#!/bin/sh\n"+cmd+"\n")
	write(t, filepath.Join(ws, "a.txt"), "changed\n")

	p, err := Patch(context.Background(), "git", ws, commit, t.TempDir(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a command planted in the workspace repo ran")
	}
	if !strings.Contains(string(p), "+changed") {
		t.Errorf("patch lacks the change:\n%s", p)
	}
}

func TestPatchTooLarge(t *testing.T) {
	ws, commit := repo(t)
	write(t, filepath.Join(ws, "big.txt"), strings.Repeat("x", 4096))
	if _, err := Patch(context.Background(), "git", ws, commit, t.TempDir(), 1024); !errors.Is(err, ErrPatchTooLarge) {
		t.Fatalf("want ErrPatchTooLarge, got %v", err)
	}
}

func TestPatchEmptyWhenNothingChanged(t *testing.T) {
	ws, commit := repo(t)
	p, err := Patch(context.Background(), "git", ws, commit, t.TempDir(), 1<<20)
	if err != nil || len(p) != 0 {
		t.Fatalf("patch %q, err %v", p, err)
	}
}
