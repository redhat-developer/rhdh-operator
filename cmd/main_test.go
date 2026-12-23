package main

import (
	"os"
	"testing"
)

func TestPprofBindAddress(t *testing.T) {
	t.Run("unset", func(t *testing.T) {
		// t.Setenv remembers the old value and restores it when the test ends.
		t.Setenv("PPROF_BIND_ADDRESS", "sentinel")
		if err := os.Unsetenv("PPROF_BIND_ADDRESS"); err != nil {
			t.Fatal(err)
		}
		if got := pprofBindAddress(); got != "" {
			t.Fatalf("unset = %q, want empty", got)
		}
	})

	t.Run("empty", func(t *testing.T) {
		t.Setenv("PPROF_BIND_ADDRESS", "")
		if got := pprofBindAddress(); got != "" {
			t.Fatalf("empty = %q, want empty", got)
		}
	})

	t.Run("loopback", func(t *testing.T) {
		t.Setenv("PPROF_BIND_ADDRESS", "127.0.0.1:6060")
		if got := pprofBindAddress(); got != "127.0.0.1:6060" {
			t.Fatalf("got %q, want 127.0.0.1:6060", got)
		}
	})
}
