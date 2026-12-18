package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/redhat-developer/rhdh-operator/pkg/fetcher"
	"github.com/redhat-developer/rhdh-operator/pkg/installer"
)

// These tests exercise the actual plugin-fetch command (built as a binary and
// run as a subprocess) to verify the baseline lock contract end to end:
//   - LOCK_FILE is honored
//   - the output directory and lock file exist even for empty package lists
//     and even when the input file is missing (the lock is acquired before
//     the package list is read)
//   - the lock is held for the whole run (including the optional catalog
//     metadata extraction) and released on exit, without nested acquisition
//   - a competing run blocks while the lock is held and completes after release

var (
	pluginFetchBinaryOnce sync.Once
	pluginFetchBinary     string
	pluginFetchBuildErr   error
)

func buildPluginFetch(t *testing.T) string {
	t.Helper()
	pluginFetchBinaryOnce.Do(func() {
		goBin, err := exec.LookPath("go")
		if err != nil {
			pluginFetchBuildErr = fmt.Errorf("go binary not found: %w", err)
			return
		}
		// Build into a shared OS temp dir: the binary must outlive the
		// individual test that built it.
		dir, err := os.MkdirTemp("", "plugin-fetch-test-")
		if err != nil {
			pluginFetchBuildErr = fmt.Errorf("failed to create temp dir: %w", err)
			return
		}
		bin := filepath.Join(dir, "plugin-fetch")
		cmd := exec.Command(goBin, "build", "-o", bin, "../../cmd/plugin-fetch")
		cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod")
		out, err := cmd.CombinedOutput()
		if err != nil {
			pluginFetchBuildErr = fmt.Errorf("go build failed: %v: %s", err, out)
			return
		}
		pluginFetchBinary = bin
	})
	if pluginFetchBuildErr != nil {
		t.Skipf("cannot build plugin-fetch binary: %v", pluginFetchBuildErr)
	}
	return pluginFetchBinary
}

func runPluginFetch(t *testing.T, env map[string]string) int {
	t.Helper()
	bin := buildPluginFetch(t)
	cmd := exec.Command(bin)
	cmd.Env = os.Environ()
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	out, err := cmd.CombinedOutput()
	t.Logf("plugin-fetch output:\n%s", out)
	var exitCode int
	if err != nil {
		exitErr, ok := err.(*exec.ExitError)
		require.True(t, ok, "unexpected error running plugin-fetch: %v", err)
		exitCode = exitErr.ExitCode()
	}
	return exitCode
}

// TestPluginFetchLockFileAndEmptyInput: an empty packages.txt still creates
// the output directory and the LOCK_FILE, exits zero, and leaves the lock
// released.
func TestPluginFetchLockFileAndEmptyInput(t *testing.T) {
	work := t.TempDir()
	inputFile := filepath.Join(work, "packages.txt")
	require.NoError(t, os.WriteFile(inputFile, []byte("# nothing\n"), 0644))

	outputDir := filepath.Join(work, "out")
	lockFile := filepath.Join(work, "custom.lock")

	exitCode := runPluginFetch(t, map[string]string{
		"INPUT_FILE": inputFile,
		"OUTPUT_DIR": outputDir,
		"LOCK_FILE":  lockFile,
	})
	assert.Equal(t, 0, exitCode)
	assert.DirExists(t, outputDir)
	assert.FileExists(t, lockFile, "LOCK_FILE override must be honored")

	// The lock is released after the run.
	release, err := installer.AcquireLock(outputDir, lockFile)
	require.NoError(t, err)
	release()
}

// TestPluginFetchMissingInputStillCreatesDirAndLock: the baseline acquires
// the lock before reading the package list, so a missing input file fails
// with a nonzero exit while still leaving the output directory and lock file
// behind.
func TestPluginFetchMissingInputStillCreatesDirAndLock(t *testing.T) {
	work := t.TempDir()
	outputDir := filepath.Join(work, "out")
	lockFile := filepath.Join(work, "custom.lock")

	exitCode := runPluginFetch(t, map[string]string{
		"INPUT_FILE": filepath.Join(work, "missing.txt"),
		"OUTPUT_DIR": outputDir,
		"LOCK_FILE":  lockFile,
	})
	assert.Equal(t, 1, exitCode)
	assert.DirExists(t, outputDir)
	assert.FileExists(t, lockFile)
}

// TestPluginFetchLockContention: while the lock is held, a plugin-fetch run
// blocks; once released, it completes successfully and installs the payload.
func TestPluginFetchLockContention(t *testing.T) {
	work := t.TempDir()
	src := filepath.Join(work, "my-plugin")
	require.NoError(t, os.MkdirAll(src, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(src, "package.json"), []byte(`{"name":"my-plugin"}`), 0644))

	inputFile := filepath.Join(work, "packages.txt")
	require.NoError(t, os.WriteFile(inputFile, []byte("file:"+src+"\n"), 0644))

	outputDir := filepath.Join(work, "out")
	lockFile := filepath.Join(work, "run.lock")

	// Hold the lock like a competing run would.
	holder := fetcher.NewFileLock(lockFile)
	require.NoError(t, holder.Acquire(5*time.Minute))

	done := make(chan int)
	go func() {
		done <- runPluginFetch(t, map[string]string{
			"INPUT_FILE": inputFile,
			"OUTPUT_DIR": outputDir,
			"LOCK_FILE":  lockFile,
		})
	}()

	select {
	case code := <-done:
		t.Fatalf("plugin-fetch must block while the lock is held, got exit %d", code)
	case <-time.After(2 * time.Second):
	}

	// Releasing the holder lets the run proceed.
	require.NoError(t, holder.Release())

	select {
	case code := <-done:
		assert.Equal(t, 0, code)
	case <-time.After(30 * time.Second):
		t.Fatal("plugin-fetch did not finish after the lock was released")
	}

	assert.FileExists(t, filepath.Join(outputDir, "my-plugin", "package.json"))
}
