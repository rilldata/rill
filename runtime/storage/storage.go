package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/mitchellh/mapstructure"
	"github.com/rilldata/rill/runtime/pkg/fileutil"
	"github.com/rilldata/rill/runtime/pkg/gcputil"
	"gocloud.dev/blob"
	"gocloud.dev/blob/gcsblob"
	"gocloud.dev/gcp"
)

type Client struct {
	dataDirPath  string
	tempDirPath  string
	bucketConfig *gcsBucketConfig
	prefixes     []string
}

func New(dataDir string, bucketCfg map[string]any) (*Client, error) {
	tempDirPath, err := os.MkdirTemp("", "rill")
	if err != nil {
		return nil, err
	}
	c := &Client{
		dataDirPath: dataDir,
		tempDirPath: tempDirPath,
	}

	if len(bucketCfg) != 0 {
		gcsBucketConfig := &gcsBucketConfig{}
		err := mapstructure.WeakDecode(bucketCfg, gcsBucketConfig)
		if err != nil {
			return nil, err
		}
		c.bucketConfig = gcsBucketConfig
	}
	return c, nil
}

func MustNew(dataDir string, bucketCfg map[string]any) *Client {
	c, err := New(dataDir, bucketCfg)
	if err != nil {
		panic(err)
	}
	return c
}

func (c *Client) WithPrefix(prefix ...string) *Client {
	newClient := &Client{
		dataDirPath:  c.dataDirPath,
		tempDirPath:  c.tempDirPath,
		bucketConfig: c.bucketConfig,
	}
	newClient.prefixes = append(newClient.prefixes, c.prefixes...)
	newClient.prefixes = append(newClient.prefixes, prefix...)
	return newClient
}

func (c *Client) RemovePrefix(ctx context.Context, prefix ...string) error {
	if c.prefixes != nil {
		return fmt.Errorf("storage: RemovePrefix is not supported for prefixed client")
	}

	dataDir, err := c.path(c.dataDirPath, prefix...)
	if err != nil {
		return err
	}
	tempDir, err := c.path(c.tempDirPath, prefix...)
	if err != nil {
		return err
	}

	// clean data dir
	removeErr := os.RemoveAll(dataDir)

	// clean temp dir
	removeErr = errors.Join(removeErr, os.RemoveAll(tempDir))

	// clean bucket
	bkt, ok, err := c.OpenBucket(ctx, prefix...)
	if err != nil {
		return errors.Join(removeErr, err)
	}
	if !ok {
		return removeErr
	}
	defer bkt.Close()

	iter := bkt.List(&blob.ListOptions{})
	for {
		obj, err := iter.Next(ctx)
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return errors.Join(removeErr, err)
		}
		err = bkt.Delete(ctx, obj.Key)
		if err != nil {
			return errors.Join(removeErr, err)
		}
	}
	return removeErr
}

func (c *Client) DataDir(elem ...string) (string, error) {
	path, err := c.path(c.dataDirPath, elem...)
	if err != nil {
		return "", err
	}
	err = os.MkdirAll(path, os.ModePerm)
	if err != nil {
		return "", err
	}
	return path, nil
}

func (c *Client) TempDir(elem ...string) (string, error) {
	path, err := c.path(c.tempDirPath, elem...)
	if err != nil {
		return "", err
	}
	err = os.MkdirAll(path, os.ModePerm)
	if err != nil {
		return "", err
	}
	return path, nil
}

func (c *Client) RandomTempDir(pattern string, elem ...string) (string, error) {
	path, err := c.TempDir(elem...)
	if err != nil {
		return "", err
	}
	path, err = os.MkdirTemp(path, pattern)
	if err != nil {
		return "", err
	}
	return path, nil
}

// OpenBucket opens the client's external bucket, scoped to the client's prefixes plus any additional elem.
// It returns false if no bucket is configured.
// The ctx scopes the open itself; the returned bucket does not retain it and stays usable after it is cancelled.
func (c *Client) OpenBucket(ctx context.Context, elem ...string) (*blob.Bucket, bool, error) {
	segments, err := c.segments(elem...)
	if err != nil {
		return nil, false, err
	}
	if c.bucketConfig == nil {
		return nil, false, nil
	}
	// Init dataBucket
	client, err := c.newGCPClient(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("could not create GCP client: %w", err)
	}

	bucket, err := gcsblob.OpenBucket(ctx, client, c.bucketConfig.Bucket, nil)
	if err != nil {
		return nil, false, fmt.Errorf("failed to open bucket %q: %w", c.bucketConfig.Bucket, err)
	}
	if len(segments) == 0 {
		return bucket, true, nil
	}
	return blob.PrefixedBucket(bucket, strings.Join(segments, "/")+"/"), true, nil
}

// path joins base with the client's prefixes and elem.
func (c *Client) path(base string, elem ...string) (string, error) {
	segments, err := c.segments(elem...)
	if err != nil {
		return "", err
	}
	return filepath.Join(append([]string{base}, segments...)...), nil
}

// segments returns the client's prefixes followed by elem.
// They often contain names from project files (such as connector names),
// so it returns an error unless each one is a single path segment that stays inside its parent directory.
func (c *Client) segments(elem ...string) ([]string, error) {
	res := make([]string, 0, len(c.prefixes)+len(elem))
	res = append(res, c.prefixes...)
	res = append(res, elem...)
	for _, s := range res {
		if !fileutil.IsPathSegment(s) {
			return nil, fmt.Errorf("storage: invalid path segment %q", s)
		}
	}
	return res, nil
}

func (c *Client) newGCPClient(ctx context.Context) (*gcp.HTTPClient, error) {
	// The credentials capture the ctx and reuse it to refresh tokens for as long as the bucket is used,
	// and some credential types bind it to the refresh request, so a cancelled ctx would permanently break a long-lived bucket.
	// Detaching cancellation costs nothing here: the call does no I/O.
	// It only parses the JSON into a lazily-refreshing token source.
	// The bucket's credentials come from the operator, not from project files, so every credential type is accepted.
	creds, err := gcputil.OperatorCredentials(context.WithoutCancel(ctx), c.bucketConfig.GoogleApplicationCredentialsJSON)
	if err != nil {
		return nil, err
	}
	// the token source returned from credentials works for all kind of credentials like serviceAccountKey, credentialsKey etc.
	return gcp.NewHTTPClient(gcp.DefaultTransport(), gcp.CredentialsTokenSource(creds))
}

type gcsBucketConfig struct {
	Bucket                           string `mapstructure:"bucket"`
	GoogleApplicationCredentialsJSON string `mapstructure:"google_application_credentials_json"`
}
