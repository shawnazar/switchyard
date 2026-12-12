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

// Package upload copies a run's artifacts from the output directory to an
// S3-compatible bucket. It runs in the uploader sidecar, the only container that
// holds the bucket credentials, and it treats the output directory as untrusted:
// the CLI container, which the agent controls, wrote it.
package upload

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"syscall"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
	"github.com/shawnazar/switchyard/internal/runner"
)

// Environment variables the job builder sets on the uploader.
const (
	EnvEndpoint       = "SWITCHYARD_S3_ENDPOINT"
	EnvBucket         = "SWITCHYARD_S3_BUCKET"
	EnvPrefix         = "SWITCHYARD_S3_PREFIX"
	EnvAddressing     = "SWITCHYARD_S3_ADDRESSING" // Path or VirtualHosted
	EnvTimeoutSeconds = "SWITCHYARD_UPLOAD_TIMEOUT_SECONDS"
	EnvRegion         = "AWS_REGION"
	EnvAccessKeyID    = "AWS_ACCESS_KEY_ID"
	EnvSecretKey      = "AWS_SECRET_ACCESS_KEY"
)

// DefaultMaxFileBytes caps one artifact; the output volume is 1 GiB.
const DefaultMaxFileBytes int64 = 1 << 30

// Config is where and how to upload.
type Config struct {
	Endpoint     string
	Bucket       string
	Prefix       string
	PathStyle    bool
	Region       string
	AccessKeyID  string
	SecretKey    string
	OutputDir    string
	MaxFileBytes int64
	HTTPClient   *http.Client // for tests; nil uses the default
	MaxAttempts  int          // per request, including retries; 0 uses the SDK default
}

// FromEnv reads the uploader's environment.
func FromEnv(getenv func(string) string) (Config, error) {
	c := Config{
		Endpoint:    getenv(EnvEndpoint),
		Bucket:      getenv(EnvBucket),
		Prefix:      getenv(EnvPrefix),
		PathStyle:   getenv(EnvAddressing) != "VirtualHosted",
		Region:      getenv(EnvRegion),
		AccessKeyID: getenv(EnvAccessKeyID),
		SecretKey:   getenv(EnvSecretKey),
		OutputDir:   getenv(runner.EnvOutputDir),
	}
	if c.OutputDir == "" {
		c.OutputDir = runner.DefaultOutputDir
	}
	if c.Region == "" {
		// S3-compatible stores ignore it, but SigV4 needs one.
		c.Region = "us-east-1"
	}
	if c.Endpoint == "" || c.Bucket == "" || c.AccessKeyID == "" || c.SecretKey == "" {
		return c, fmt.Errorf("%s, %s and the access key are required", EnvEndpoint, EnvBucket)
	}
	return c, nil
}

// artifacts are the only files uploaded, by name. Nothing else in the output
// directory is read.
var artifacts = []struct {
	file string
	set  func(*switchyardv1alpha1.Artifacts, string)
}{
	{runner.StreamFile, func(a *switchyardv1alpha1.Artifacts, u string) { a.Stream = u }},
	{runner.ResultFile, func(a *switchyardv1alpha1.Artifacts, u string) { a.Result = u }},
	{runner.PatchFile, func(a *switchyardv1alpha1.Artifacts, u string) { a.Patch = u }},
}

// Report is what the uploader writes to its termination message.
type Report struct {
	Artifacts switchyardv1alpha1.Artifacts `json:"artifacts,omitzero"`
	Errors    []string                     `json:"errors,omitempty"`
}

// Upload sends each artifact that exists. A missing file is skipped (a failed
// run may have no patch); any other problem is recorded and the rest still go.
func Upload(ctx context.Context, c Config) Report {
	client := newClient(c)
	if c.MaxFileBytes <= 0 {
		c.MaxFileBytes = DefaultMaxFileBytes
	}
	var r Report
	for _, a := range artifacts {
		key := path.Join(c.Prefix, a.file)
		err := put(ctx, client, c, a.file, key)
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			r.Errors = append(r.Errors, fmt.Sprintf("%s: %v", a.file, err))
		default:
			a.set(&r.Artifacts, "s3://"+c.Bucket+"/"+key)
		}
	}
	return r
}

func newClient(c Config) *s3.Client {
	creds := aws.Credentials{AccessKeyID: c.AccessKeyID, SecretAccessKey: c.SecretKey, Source: "switchyard"}
	return s3.New(s3.Options{
		Region:       c.Region,
		BaseEndpoint: aws.String(c.Endpoint),
		UsePathStyle: c.PathStyle,
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return creds, nil
		}),
		// Many S3-compatible stores reject the newer default checksum trailers.
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
		HTTPClient:                 httpClient(c.HTTPClient),
		RetryMaxAttempts:           c.MaxAttempts,
	})
}

func httpClient(h *http.Client) s3.HTTPClient {
	if h == nil {
		return nil
	}
	return h
}

func put(ctx context.Context, client *s3.Client, c Config, name, key string) error {
	f, size, err := openArtifact(filepath.Join(c.OutputDir, name), c.MaxFileBytes)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	_, err = client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(c.Bucket),
		Key:           aws.String(key),
		Body:          io.NewSectionReader(f, 0, size),
		ContentLength: aws.Int64(size),
		ContentType:   aws.String(contentType(name)),
	})
	return err
}

// openArtifact opens a regular file and nothing else. The agent could replace an
// artifact with a symlink (to this container's /proc/self/environ, which holds the
// bucket keys), a FIFO that blocks forever, or a device. O_NOFOLLOW refuses the
// symlink, O_NONBLOCK keeps a FIFO from blocking the open, and fstat on the open
// descriptor checks what was actually opened.
func openArtifact(p string, maxBytes int64) (*os.File, int64, error) {
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, 0, errors.New("is a symlink, not uploaded")
		}
		return nil, 0, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, 0, err
	}
	if !st.Mode().IsRegular() {
		_ = f.Close()
		return nil, 0, fmt.Errorf("is not a regular file (%s), not uploaded", st.Mode().Type())
	}
	if st.Size() > maxBytes {
		_ = f.Close()
		return nil, 0, fmt.Errorf("is %d bytes, over the %d byte cap, not uploaded", st.Size(), maxBytes)
	}
	return f, st.Size(), nil
}

func contentType(name string) string {
	switch filepath.Ext(name) {
	case ".json":
		return "application/json"
	case ".jsonl":
		return "application/x-ndjson"
	default:
		return "text/plain; charset=utf-8"
	}
}
