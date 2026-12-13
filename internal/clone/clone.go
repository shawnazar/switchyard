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

// Package clone checks out one commit of a Git repository into the workspace for
// the clone init container. It runs the git CLI with a locked-down configuration:
//
//   - the token reaches git only through per-process configuration in the
//     environment (GIT_CONFIG_*), scoped to the repository's origin, so it is
//     never written to .git/config, the remote URL or any file in the workspace;
//   - only https is allowed (plain http only in tests), redirects are not followed,
//     hooks and submodules are off, system and global config are ignored;
//   - the result is verified: HEAD must equal the requested commit.
package clone

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
	"github.com/shawnazar/switchyard/internal/runner"
)

// Username sent with the token in HTTP Basic auth. GitHub, GitLab and Gitea accept
// any username with a personal or app token; this one is GitHub's convention.
const Username = "x-access-token"

const vFalse = "false"

var commitRE = regexp.MustCompile(`^[0-9a-f]{40}$`)

// Options for one clone.
type Options struct {
	GitURL    string
	Commit    string
	Token     string // optional
	Workspace string
	Git       string // git binary; default "git"
	// AllowHTTP permits plain http. Tests only; the clone command never sets it.
	AllowHTTP bool
	// ExtraConfig is added to git's configuration, for tests (such as protocol.version=0).
	ExtraConfig map[string]string
}

// Run clones and verifies. It returns the report for the termination message and
// the exit code: 0, runner.ExitCommitMismatch, or 1 for other failures.
func Run(ctx context.Context, o Options) (runner.Report, int) {
	if err := validate(o); err != nil {
		return fail(switchyardv1alpha1.RunResultFailed, err.Error()), 1
	}
	g := &git{o: o}
	steps := [][]string{
		{"init", "--quiet", o.Workspace},
		{"-C", o.Workspace, "remote", "add", "origin", o.GitURL},
	}
	for _, args := range steps {
		if _, err := g.run(ctx, args...); err != nil {
			return fail(switchyardv1alpha1.RunResultFailed, err.Error()), 1
		}
	}
	// Shallow fetch of the exact commit. Servers that refuse a want for a bare SHA
	// (protocol v0 without allowReachableSHA1InWant) get a full fetch instead.
	if _, err := g.run(ctx, "-C", o.Workspace, "fetch", "--quiet", "--no-tags", "--depth=1", "origin", o.Commit); err != nil {
		if _, err := g.run(ctx, "-C", o.Workspace, "fetch", "--quiet", "--no-tags", "origin",
			"+refs/heads/*:refs/remotes/origin/*", "+refs/tags/*:refs/tags/*"); err != nil {
			return fail(switchyardv1alpha1.RunResultFailed, err.Error()), 1
		}
	}
	if _, err := g.run(ctx, "-C", o.Workspace, "checkout", "--quiet", "--detach", o.Commit); err != nil {
		return fail(switchyardv1alpha1.RunResultCommitMismatch,
			"commit "+o.Commit+" is not in the repository"), runner.ExitCommitMismatch
	}
	head, err := g.run(ctx, "-C", o.Workspace, "rev-parse", "HEAD")
	if err != nil {
		return fail(switchyardv1alpha1.RunResultFailed, err.Error()), 1
	}
	if head != o.Commit {
		return fail(switchyardv1alpha1.RunResultCommitMismatch,
			fmt.Sprintf("HEAD is %s, want %s", head, o.Commit)), runner.ExitCommitMismatch
	}
	return runner.Report{Result: switchyardv1alpha1.RunResultSucceeded}, 0
}

func validate(o Options) error {
	if !commitRE.MatchString(o.Commit) {
		return errors.New("commit must be 40 lowercase hex characters")
	}
	u, err := url.Parse(o.GitURL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("gitURL must be an https URL without credentials, query or fragment")
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !o.AllowHTTP) {
		return errors.New("gitURL must use https")
	}
	if o.Workspace == "" {
		return errors.New("workspace is not set")
	}
	return nil
}

func fail(result switchyardv1alpha1.RunResult, msg string) runner.Report {
	return runner.Report{Result: result, Message: msg}
}

type git struct{ o Options }

// env is the whole environment of a git process. Nothing is inherited, so a
// variable set on the container cannot change git's behavior.
func (g *git) env() []string {
	cfg := [][2]string{
		{"protocol.allow", "never"},
		{"protocol.https.allow", "always"},
		{"http.followRedirects", vFalse},
		{"core.hooksPath", "/dev/null"},
		{"core.askPass", ""},
		{"credential.helper", ""},
		{"submodule.recurse", vFalse},
		{"fetch.recurseSubmodules", vFalse},
		{"advice.detachedHead", vFalse},
		{"init.defaultBranch", "main"},
	}
	if g.o.AllowHTTP {
		cfg = append(cfg, [2]string{"protocol.http.allow", "always"})
	}
	if g.o.Token != "" {
		basic := base64.StdEncoding.EncodeToString([]byte(Username + ":" + g.o.Token))
		cfg = append(cfg, [2]string{"http." + origin(g.o.GitURL) + ".extraHeader", "Authorization: Basic " + basic})
	}
	for k, v := range g.o.ExtraConfig {
		cfg = append(cfg, [2]string{k, v})
	}
	env := make([]string, 0, 7+2*len(cfg))
	env = append(env,
		"HOME="+os.TempDir(),
		"PATH=/usr/bin:/bin",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_LFS_SKIP_SMUDGE=1",
		"GIT_CONFIG_COUNT="+strconv.Itoa(len(cfg)),
	)
	for i, kv := range cfg {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, kv[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, kv[1]))
	}
	// The operator's outbound proxy, if any, is the only thing inherited.
	for _, k := range proxyEnv {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// proxyEnv are the proxy variables git reads, as the job builder sets them.
var proxyEnv = []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "NO_PROXY", "no_proxy"}

func (g *git) run(ctx context.Context, args ...string) (string, error) {
	bin := g.o.Git
	if bin == "" {
		bin = "git"
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = g.env()
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[len(args)-1:][0], err, g.redact(lastLine(stderr.String())))
	}
	return strings.TrimSpace(stdout.String()), nil
}

// redact removes the token from git's messages before they reach a report or log.
func (g *git) redact(s string) string {
	if g.o.Token == "" {
		return s
	}
	s = strings.ReplaceAll(s, g.o.Token, "[redacted]")
	basic := base64.StdEncoding.EncodeToString([]byte(Username + ":" + g.o.Token))
	return strings.ReplaceAll(s, basic, "[redacted]")
}

// origin is scheme://host[:port]/ of the URL, the scope for the auth header.
func origin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Scheme + "://" + u.Host + "/"
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	const max = 500
	if len(s) > max {
		s = s[:max]
	}
	return s
}
