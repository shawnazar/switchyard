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

package clone

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
	"github.com/shawnazar/switchyard/internal/runner"
)

const exampleURL = "https://git.example.com/app.git"

const token = "REPLACE_ME-test-token-0123456789"

// server is a real git smart-HTTP server (git http-backend) holding one repo
// with two commits. It requires the token when auth is true.
type server struct {
	url           string
	first, second string
	sawAuth       bool
}

func gitCmd(t *testing.T, dir string, args ...string) string {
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

func newServer(t *testing.T, auth bool, serverConfig ...string) *server {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	root := t.TempDir()
	work := filepath.Join(root, "work")
	gitCmd(t, root, "init", "--quiet", "-b", "main", work)
	if err := os.WriteFile(filepath.Join(work, "a.txt"), []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, work, "add", ".")
	gitCmd(t, work, "commit", "--quiet", "-m", "one")
	s := &server{first: gitCmd(t, work, "rev-parse", "HEAD")}
	if err := os.WriteFile(filepath.Join(work, "a.txt"), []byte("two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitCmd(t, work, "commit", "--quiet", "-am", "two")
	s.second = gitCmd(t, work, "rev-parse", "HEAD")
	repos := filepath.Join(root, "repos")
	gitCmd(t, root, "clone", "--quiet", "--bare", work, filepath.Join(repos, "app.git"))
	bare := filepath.Join(repos, "app.git")
	gitCmd(t, bare, "config", "http.receivepack", "false")
	for i := 0; i+1 < len(serverConfig); i += 2 {
		gitCmd(t, bare, "config", serverConfig[i], serverConfig[i+1])
	}
	execPath := gitCmd(t, root, "--exec-path")
	backend := &cgi.Handler{
		Path:       filepath.Join(execPath, "git-http-backend"),
		Env:        []string{"GIT_PROJECT_ROOT=" + repos, "GIT_HTTP_EXPORT_ALL=1"},
		InheritEnv: []string{"PATH"},
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(Username+":"+token))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == want {
			s.sawAuth = true
		} else if auth {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL + "/app.git"
	return s
}

func opts(t *testing.T, s *server, commit string) Options {
	t.Helper()
	return Options{GitURL: s.url, Commit: commit, Workspace: filepath.Join(t.TempDir(), "workspace"), AllowHTTP: true}
}

func TestClonesTheRequestedCommit(t *testing.T) {
	s := newServer(t, false)
	o := opts(t, s, s.first) // not the tip, so a plain clone of main would be wrong
	rep, code := Run(context.Background(), o)
	if code != 0 || rep.Result != switchyardv1alpha1.RunResultSucceeded {
		t.Fatalf("exit %d, report %+v", code, rep)
	}
	b, err := os.ReadFile(filepath.Join(o.Workspace, "a.txt"))
	if err != nil || string(b) != "one\n" {
		t.Fatalf("workspace content %q, %v", b, err)
	}
}

func TestFallsBackWhenTheServerRefusesShaWants(t *testing.T) {
	s := newServer(t, false, "uploadpack.allowReachableSHA1InWant", "false", "uploadpack.allowAnySHA1InWant", "false")
	o := opts(t, s, s.first)
	o.ExtraConfig = map[string]string{"protocol.version": "0"}
	if rep, code := Run(context.Background(), o); code != 0 {
		t.Fatalf("exit %d, report %+v", code, rep)
	}
}

func TestTokenIsSentButNeverStored(t *testing.T) {
	s := newServer(t, true)
	o := opts(t, s, s.second)
	o.Token = token
	if rep, code := Run(context.Background(), o); code != 0 {
		t.Fatalf("exit %d, report %+v", code, rep)
	}
	if !s.sawAuth {
		t.Fatal("server never saw the token")
	}
	basic := base64.StdEncoding.EncodeToString([]byte(Username + ":" + token))
	err := filepath.WalkDir(o.Workspace, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.Contains(b, []byte(token)) || bytes.Contains(b, []byte(basic)) {
			t.Errorf("token found in %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestMissingTokenFails(t *testing.T) {
	s := newServer(t, true)
	rep, code := Run(context.Background(), opts(t, s, s.second))
	if code != 1 || rep.Result != switchyardv1alpha1.RunResultFailed {
		t.Fatalf("exit %d, report %+v", code, rep)
	}
}

func TestWrongTokenIsRedacted(t *testing.T) {
	s := newServer(t, true)
	o := opts(t, s, s.second)
	o.Token = "REPLACE_ME-wrong-token-9876543210"
	rep, code := Run(context.Background(), o)
	if code != 1 {
		t.Fatalf("exit %d", code)
	}
	if strings.Contains(rep.Message, o.Token) {
		t.Fatalf("report leaks the token: %q", rep.Message)
	}
}

func TestUnknownCommitIsCommitMismatch(t *testing.T) {
	s := newServer(t, false)
	rep, code := Run(context.Background(), opts(t, s, strings.Repeat("a", 40)))
	if code != runner.ExitCommitMismatch || rep.Result != switchyardv1alpha1.RunResultCommitMismatch {
		t.Fatalf("exit %d, report %+v", code, rep)
	}
}

func TestRejectsUnsafeInput(t *testing.T) {
	good := strings.Repeat("a", 40)
	for _, o := range []Options{
		{GitURL: "http://git.example.com/app.git", Commit: good, Workspace: "/w"},
		{GitURL: "file:///etc", Commit: good, Workspace: "/w"},
		{GitURL: "ext::sh -c id", Commit: good, Workspace: "/w"},
		{GitURL: "https://user:pass@git.example.com/app.git", Commit: good, Workspace: "/w"},
		{GitURL: exampleURL, Commit: "main", Workspace: "/w"},
		{GitURL: exampleURL, Commit: good},
	} {
		if rep, code := Run(context.Background(), o); code != 1 || rep.Result != switchyardv1alpha1.RunResultFailed {
			t.Errorf("%+v: exit %d, report %+v", o, code, rep)
		}
	}
}

func TestProxyIsInherited(t *testing.T) {
	t.Setenv("https_proxy", "http://proxy.example.com:3128")
	t.Setenv("NO_PROXY", ".svc")
	env := (&git{o: Options{GitURL: exampleURL}}).env()
	for _, want := range []string{"https_proxy=http://proxy.example.com:3128", "NO_PROXY=.svc"} {
		if !slices.Contains(env, want) {
			t.Errorf("git env lacks %s", want)
		}
	}
}

func TestEnvironmentIsNotInherited(t *testing.T) {
	t.Setenv("GIT_SSH_COMMAND", "touch /tmp/pwned")
	g := &git{o: Options{GitURL: exampleURL, Token: token}}
	env := strings.Join(g.env(), "\n")
	if strings.Contains(env, "GIT_SSH_COMMAND") {
		t.Error("container environment leaked into git")
	}
	if !strings.Contains(env, "http.https://git.example.com/.extraHeader") {
		t.Error("auth header is not scoped to the repository's origin")
	}
	for _, want := range []string{"protocol.allow\nGIT_CONFIG_VALUE_0=never", "core.hooksPath"} {
		if !strings.Contains(env, want) {
			t.Errorf("env lacks %q", want)
		}
	}
}
