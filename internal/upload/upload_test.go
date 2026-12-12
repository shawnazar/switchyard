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

package upload

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/shawnazar/switchyard/internal/runner"
)

const fakeSecret = "REPLACE_ME-secret-access-key"

// fakeS3 records PUT requests.
type fakeS3 struct {
	mu   sync.Mutex
	puts map[string]putReq
	fail bool
}

type putReq struct {
	host, auth, contentType string
	body                    []byte
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `<Error><Code>AccessDenied</Code><Message>no</Message></Error>`)
		return
	}
	if r.Method != http.MethodPut {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	f.puts[r.URL.Path] = putReq{host: r.Host, auth: r.Header.Get("Authorization"),
		contentType: r.Header.Get("Content-Type"), body: body}
	w.Header().Set("ETag", `"x"`)
}

func setup(t *testing.T, files map[string]string) (*fakeS3, *httptest.Server, Config) {
	t.Helper()
	f := &fakeS3{puts: map[string]putReq{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return f, srv, Config{
		Endpoint: srv.URL, Bucket: "runs", Prefix: "switchyard/team-a/fix-1-uid/0", PathStyle: true,
		Region: "us-east-1", AccessKeyID: "REPLACE_ME-access-key", SecretKey: fakeSecret,
		OutputDir: dir, MaxAttempts: 1,
	}
}

func all() map[string]string {
	return map[string]string{runner.StreamFile: "{\"type\":\"result\"}\n", runner.ResultFile: `{"type":"result"}`,
		runner.PatchFile: "diff --git a/x b/x\n"}
}

func TestUploadPathStyle(t *testing.T) {
	f, srv, c := setup(t, all())
	r := Upload(context.Background(), c)
	if len(r.Errors) > 0 {
		t.Fatal(r.Errors)
	}
	host := strings.TrimPrefix(srv.URL, "http://")
	for name, ct := range map[string]string{runner.StreamFile: "application/x-ndjson",
		runner.ResultFile: "application/json", runner.PatchFile: "text/plain; charset=utf-8"} {
		p, ok := f.puts["/runs/switchyard/team-a/fix-1-uid/0/"+name]
		if !ok {
			t.Fatalf("%s not uploaded: %v", name, f.puts)
		}
		if p.host != host || !strings.HasPrefix(p.auth, "AWS4-HMAC-SHA256 Credential=REPLACE_ME-access-key/") ||
			p.contentType != ct || string(p.body) != all()[name] {
			t.Errorf("%s: %+v", name, p)
		}
		if strings.Contains(p.auth, fakeSecret) {
			t.Error("secret key sent in a header")
		}
	}
	want := "s3://runs/switchyard/team-a/fix-1-uid/0/"
	if r.Artifacts.Stream != want+runner.StreamFile || r.Artifacts.Result != want+runner.ResultFile ||
		r.Artifacts.Patch != want+runner.PatchFile {
		t.Errorf("%+v", r.Artifacts)
	}
}

func TestUploadVirtualHosted(t *testing.T) {
	f, srv, c := setup(t, all())
	addr := srv.Listener.Addr().String()
	_, port, _ := net.SplitHostPort(addr)
	c.Endpoint = "http://s3.example.com:" + port
	c.PathStyle = false
	// Send every connection to the test server, whatever host the SDK asks for.
	c.HTTPClient = &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}}
	if r := Upload(context.Background(), c); len(r.Errors) > 0 {
		t.Fatal(r.Errors)
	}
	p, ok := f.puts["/switchyard/team-a/fix-1-uid/0/"+runner.ResultFile]
	if !ok || p.host != "runs.s3.example.com:"+port {
		t.Fatalf("%+v %v", p, f.puts)
	}
}

func TestMissingFilesAreSkipped(t *testing.T) {
	f, _, c := setup(t, map[string]string{runner.StreamFile: "x\n"})
	r := Upload(context.Background(), c)
	if len(r.Errors) > 0 || len(f.puts) != 1 || r.Artifacts.Patch != "" || r.Artifacts.Stream == "" {
		t.Fatalf("%+v %v", r, f.puts)
	}
}

// The agent controls the output directory. A symlink to this container's
// environment would upload the bucket keys.
func TestSymlinkIsNotFollowed(t *testing.T) {
	f, _, c := setup(t, map[string]string{runner.StreamFile: "x\n"})
	secretFile := filepath.Join(t.TempDir(), "environ")
	if err := os.WriteFile(secretFile, []byte("AWS_SECRET_ACCESS_KEY="+fakeSecret), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretFile, filepath.Join(c.OutputDir, runner.ResultFile)); err != nil {
		t.Fatal(err)
	}
	r := Upload(context.Background(), c)
	if len(r.Errors) != 1 || !strings.Contains(r.Errors[0], "symlink") || r.Artifacts.Result != "" {
		t.Fatalf("%+v", r)
	}
	for k, p := range f.puts {
		if strings.Contains(string(p.body), fakeSecret) {
			t.Fatalf("%s carries the secret", k)
		}
	}
	if r.Artifacts.Stream == "" {
		t.Error("the other artifacts were not uploaded")
	}
}

func TestFIFODoesNotBlock(t *testing.T) {
	_, _, c := setup(t, nil)
	if err := syscall.Mkfifo(filepath.Join(c.OutputDir, runner.StreamFile), 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan Report, 1)
	go func() { done <- Upload(context.Background(), c) }()
	select {
	case r := <-done:
		if len(r.Errors) != 1 || !strings.Contains(r.Errors[0], "not a regular file") {
			t.Fatalf("%+v", r)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("blocked on a FIFO")
	}
}

func TestDirectoryAndOversizeAreRefused(t *testing.T) {
	f, _, c := setup(t, map[string]string{runner.StreamFile: strings.Repeat("x", 100)})
	if err := os.Mkdir(filepath.Join(c.OutputDir, runner.PatchFile), 0o700); err != nil {
		t.Fatal(err)
	}
	c.MaxFileBytes = 10
	r := Upload(context.Background(), c)
	if len(r.Errors) != 2 || len(f.puts) != 0 {
		t.Fatalf("%+v %v", r, f.puts)
	}
}

func TestStoreErrorIsReported(t *testing.T) {
	f, _, c := setup(t, all())
	f.fail = true
	r := Upload(context.Background(), c)
	if len(r.Errors) != 3 || r.Artifacts.Result != "" || !strings.Contains(r.Errors[0], "AccessDenied") {
		t.Fatalf("%+v", r)
	}
	for _, e := range r.Errors {
		if strings.Contains(e, fakeSecret) {
			t.Fatal("error leaks the secret")
		}
	}
}

func TestFromEnv(t *testing.T) {
	env := map[string]string{EnvEndpoint: "https://s3.example.com", EnvBucket: "b", EnvPrefix: "p",
		EnvAccessKeyID: "a", EnvSecretKey: "s", EnvAddressing: "VirtualHosted"}
	c, err := FromEnv(func(k string) string { return env[k] })
	if err != nil || c.PathStyle || c.Region != "us-east-1" || c.OutputDir != runner.DefaultOutputDir {
		t.Fatalf("%+v %v", c, err)
	}
	delete(env, EnvSecretKey)
	if _, err := FromEnv(func(k string) string { return env[k] }); err == nil {
		t.Error("accepted missing credentials")
	}
}
