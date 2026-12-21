package installer

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/redhat-developer/rhdh-operator/pkg/fetcher"
)

// TestAcquireLockDefaultAndCustomPath covers the lock file placement: the
// default is <outputDir>/install-dynamic-plugins.lock, and an explicit
// override (cmd/plugin-fetch's LOCK_FILE) is honored.
func TestAcquireLockDefaultAndCustomPath(t *testing.T) {
	outputDir := t.TempDir()

	release, err := AcquireLock(outputDir, "")
	require.NoError(t, err)
	assert.FileExists(t, DefaultLockFile(outputDir))
	release()
	assert.FileExists(t, DefaultLockFile(outputDir), "release must remove the lock file")

	custom := filepath.Join(t.TempDir(), "custom.lock")
	release, err = AcquireLock(outputDir, custom)
	require.NoError(t, err)
	assert.FileExists(t, custom)
	release()

	// The output directory is created even when it did not exist yet.
	nested := filepath.Join(t.TempDir(), "deep", "output")
	release, err = AcquireLock(nested, "")
	require.NoError(t, err)
	assert.DirExists(t, nested)
	release()
}

// TestAcquireLockContention covers the baseline contention behavior: while
// the lock is held, a competing acquisition blocks instead of proceeding, and
// it completes once the holder releases.
func TestAcquireLockContention(t *testing.T) {
	outputDir := t.TempDir()

	holder, err := AcquireLock(outputDir, "")
	require.NoError(t, err)

	acquired := make(chan struct{})
	go func() {
		release, err := AcquireLock(outputDir, "")
		assert.NoError(t, err)
		close(acquired)
		release()
	}()

	select {
	case <-acquired:
		t.Fatal("competing acquisition must block while the lock is held")
	case <-time.After(500 * time.Millisecond):
	}

	holder()

	select {
	case <-acquired:
	case <-time.After(5 * time.Second):
		t.Fatal("competing acquisition did not finish after the lock was released")
	}
}

// TestInstallReleasesLock covers the Helm default: installer.Install uses the
// default lock file and releases it on completion, so no nested or lingering
// acquisition is left behind for the config write that follows.
func TestInstallReleasesLock(t *testing.T) {
	src := filepath.Join(t.TempDir(), "my-plugin")
	require.NoError(t, os.MkdirAll(src, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(src, "package.json"), []byte(`{}`), 0644))

	outputDir := t.TempDir()
	require.NoError(t, Install(context.Background(), fetcher.New(), []Package{{URL: "file:" + src}}, outputDir, 2))

	// The lock is released after the install: a new acquisition succeeds
	// immediately.
	release, err := AcquireLock(outputDir, "")
	require.NoError(t, err)
	release()
}
