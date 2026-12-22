package avatarstore

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// failingServer answers every request with a 500, like a broken object store.
func failingServer(t *testing.T) *S3Store {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	store, err := NewS3Store(S3Config{Endpoint: strings.TrimPrefix(srv.URL, "http://"), Bucket: "b",
		AccessKey: "k", SecretKey: "s", PublicURL: srv.URL + "/b/"})
	require.NoError(t, err)
	return store
}

func TestNewS3StoreRejectsAnInvalidEndpoint(t *testing.T) {
	_, err := NewS3Store(S3Config{Endpoint: "http://not-a-host/with/path", Bucket: "b"})
	assert.Error(t, err)
}

func TestNewS3StoreTrimsTheTrailingSlashOfThePublicURL(t *testing.T) {
	store, err := NewS3Store(S3Config{Endpoint: "localhost:9000", Bucket: "b", AccessKey: "k", SecretKey: "s", PublicURL: "https://cdn.test/b///"})
	require.NoError(t, err)
	assert.Equal(t, "https://cdn.test/b", store.publicURL)
}

func TestS3StorePutWrapsStorageErrors(t *testing.T) {
	store := failingServer(t)
	url, err := store.Put(context.Background(), "avatars/u1.png", "image/png", strings.NewReader("x"), 1)
	require.Error(t, err)
	assert.Empty(t, url)
	assert.Contains(t, err.Error(), "store avatar")
}

func TestS3StoreDeleteReportsStorageErrorsOnlyForItsOwnURLs(t *testing.T) {
	store := failingServer(t)
	assert.Error(t, store.Delete(context.Background(), store.publicURL+"/avatars/u1.png"))
	assert.NoError(t, store.Delete(context.Background(), "https://elsewhere.test/u1.png"))
}

func TestDiskStorePutErrors(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "file")
	require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o600))

	// The directory cannot be created: its parent is a regular file.
	_, err := DiskStore{Dir: filepath.Join(blocker, "sub"), URLPrefix: "/a/"}.Put(context.Background(), "k.png", "", strings.NewReader("x"), 1)
	assert.Error(t, err)

	// The target file cannot be created: a directory already has that name.
	require.NoError(t, os.Mkdir(filepath.Join(dir, "k.png"), 0o750))
	_, err = DiskStore{Dir: dir, URLPrefix: "/a/"}.Put(context.Background(), "k.png", "", strings.NewReader("x"), 1)
	assert.Error(t, err)

	// The body cannot be read.
	_, err = DiskStore{Dir: dir, URLPrefix: "/a/"}.Put(context.Background(), "ok.png", "", errReader{}, 1)
	assert.Error(t, err)
}

func TestDiskStoreDeleteEdgeCases(t *testing.T) {
	dir := t.TempDir()
	store := DiskStore{Dir: dir, URLPrefix: "/a/"}
	ctx := context.Background()

	assert.NoError(t, store.Delete(ctx, "/a/missing.png"), "an already deleted file is not an error")
	assert.NoError(t, store.Delete(ctx, "/other/x.png"), "foreign prefix")
	assert.NoError(t, store.Delete(ctx, "/a/"), "empty name")
	assert.NoError(t, store.Delete(ctx, `/a/..\x`), "backslash")

	// Removing a non-empty directory fails with something other than "not exist".
	sub := filepath.Join(dir, "d")
	require.NoError(t, os.Mkdir(sub, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(sub, "f"), []byte("x"), 0o600))
	assert.Error(t, store.Delete(ctx, "/a/d"))
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("read failed") }
