//go:build unix

package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestRootSet_RejectsFIFOWithoutBlocking(t *testing.T) {
	t.Parallel()

	rootDir := t.TempDir()
	specsDir := filepath.Join(rootDir, "specs")
	if err := os.Mkdir(specsDir, 0o750); err != nil {
		t.Fatalf("mkdir specs: %v", err)
	}
	directFIFO := filepath.Join(rootDir, "trap.choreo")
	if err := syscall.Mkfifo(directFIFO, 0o600); err != nil {
		t.Fatalf("mkfifo direct: %v", err)
	}
	walkedFIFO := filepath.Join(specsDir, "walked.choreo")
	if err := syscall.Mkfifo(walkedFIFO, 0o600); err != nil {
		t.Fatalf("mkfifo walked: %v", err)
	}

	rs, err := OpenRootSet([]string{rootDir})
	if err != nil {
		t.Fatalf("OpenRootSet: %v", err)
	}
	defer func() { _ = rs.Close() }()

	for _, target := range []string{"trap.choreo", "specs"} {
		t.Run(target, func(t *testing.T) {
			done := make(chan error, 1)
			go func() {
				_, loadErr := rs.LoadSpecPath(target)
				done <- loadErr
			}()
			select {
			case loadErr := <-done:
				if loadErr == nil || !strings.Contains(loadErr.Error(), "not a regular file") {
					t.Fatalf("LoadSpecPath(%q) error = %v, want non-regular file error", target, loadErr)
				}
			case <-time.After(2 * time.Second):
				t.Fatalf("LoadSpecPath(%q) blocked on FIFO", target)
			}
		})
	}

	// Verify the non-blocking open flag returns immediately even without pre-open Stat filtering.
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		t.Fatalf("OpenRoot: %v", err)
	}
	defer func() { _ = root.Close() }()

	openDone := make(chan error, 1)
	go func() {
		f, openErr := root.OpenFile("trap.choreo", os.O_RDONLY|rootOpenNonBlockFlag, 0)
		if openErr != nil {
			openDone <- openErr
			return
		}
		defer func() { _ = f.Close() }()
		fInfo, statErr := f.Stat()
		if statErr != nil {
			openDone <- statErr
			return
		}
		openDone <- validateRegularSpecInfo("trap.choreo", fInfo)
	}()
	select {
	case openErr := <-openDone:
		if openErr == nil || !strings.Contains(openErr.Error(), "not a regular file") {
			t.Fatalf("non-blocking open validation error = %v, want non-regular file error", openErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("OpenFile with rootOpenNonBlockFlag blocked on FIFO")
	}
}
