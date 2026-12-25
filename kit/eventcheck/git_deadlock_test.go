package eventcheck

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestSniffGitBlobs_ReturnsPromptlyOnBlobSizeMismatchWithLargeOutput(t *testing.T) {
	t.Parallel()

	repoDir, largeSHA, _ := initLargeBlobTestRepo(t)
	targets := []gitInspectTarget{
		{sha: largeSHA, relPath: "large.go", size: 1},
	}

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	var collector sniffCollector
	err := sniffGitBlobs(ctx, repoDir, targets, &collector)
	if err == nil {
		t.Fatal("expected size mismatch error, got nil")
	}
	if ctx.Err() != nil {
		t.Fatalf("expected sniffGitBlobs to return before context deadline, ctxErr=%v err=%v", ctx.Err(), err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected stream error rather than context deadline exceeded: %v", err)
	}
	if !strings.Contains(err.Error(), "invalid blob size") {
		t.Fatalf("expected invalid blob size error, got: %v", err)
	}
}

func TestSniffGitBlobs_ReturnsPromptlyOnHeaderMismatchWithLargeTrailingOutput(t *testing.T) {
	t.Parallel()

	repoDir, largeSHA, largeSize := initLargeBlobTestRepo(t)
	targets := []gitInspectTarget{
		{sha: strings.Repeat("0", 40), relPath: "missing.go", size: 0},
		{sha: largeSHA, relPath: "large.go", size: largeSize},
	}

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	var collector sniffCollector
	err := sniffGitBlobs(ctx, repoDir, targets, &collector)
	if err == nil {
		t.Fatal("expected unexpected header error, got nil")
	}
	if ctx.Err() != nil {
		t.Fatalf("expected sniffGitBlobs to return before context deadline, ctxErr=%v err=%v", ctx.Err(), err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected stream error rather than context deadline exceeded: %v", err)
	}
	if !strings.Contains(err.Error(), "unexpected git object header") {
		t.Fatalf("expected unexpected git object header error, got: %v", err)
	}
}

func TestSniffGitBlobs_ReturnsPromptlyOnHeaderMismatchWithLargeBatchInput(t *testing.T) {
	t.Parallel()

	repoDir, largeSHA, largeSize := initLargeBlobTestRepo(t)
	const trailingCount = 2500
	targets := make([]gitInspectTarget, 0, trailingCount+1)
	targets = append(targets, gitInspectTarget{
		sha:     strings.Repeat("0", 40),
		relPath: "missing.go",
		size:    0,
	})
	for range trailingCount {
		targets = append(targets, gitInspectTarget{
			sha:     largeSHA,
			relPath: "large.go",
			size:    largeSize,
		})
	}

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	var collector sniffCollector
	err := sniffGitBlobs(ctx, repoDir, targets, &collector)
	if err == nil {
		t.Fatal("expected unexpected header error, got nil")
	}
	if ctx.Err() != nil {
		t.Fatalf("expected sniffGitBlobs to return before context deadline, ctxErr=%v err=%v", ctx.Err(), err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected stream error rather than context deadline exceeded: %v", err)
	}
	if !strings.Contains(err.Error(), "unexpected git object header") {
		t.Fatalf("expected unexpected git object header error, got: %v", err)
	}
}

func TestFormatSniffBatchError(t *testing.T) {
	t.Parallel()

	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()

	streamErr := errors.New("unexpected git object header")
	eofErr := io.EOF
	unexpectedEOFErr := io.ErrUnexpectedEOF
	writeErr := errors.New("broken pipe")
	waitErr := errors.New("exit status 128")

	tests := []struct {
		name      string
		ctx       context.Context
		readErr   error
		writeErr  error
		waitErr   error
		stderrMsg string
		wantIs    error
		wantSub   string
		wantNil   bool
	}{
		{
			name:    "all nil returns nil",
			ctx:     t.Context(),
			wantNil: true,
		},
		{
			name:     "preserves non-EOF stream error when context is active",
			ctx:      t.Context(),
			readErr:  streamErr,
			writeErr: writeErr,
			waitErr:  waitErr,
			wantIs:   streamErr,
		},
		{
			name:     "preserves non-EOF stream error when context is canceled",
			ctx:      canceledCtx,
			readErr:  streamErr,
			writeErr: writeErr,
			waitErr:  waitErr,
			wantIs:   streamErr,
		},
		{
			name:    "maps EOF stream error to context error when context is canceled",
			ctx:     canceledCtx,
			readErr: eofErr,
			waitErr: waitErr,
			wantIs:  context.Canceled,
		},
		{
			name:    "maps unexpected EOF stream error to context error when context is canceled",
			ctx:     canceledCtx,
			readErr: unexpectedEOFErr,
			waitErr: waitErr,
			wantIs:  context.Canceled,
		},
		{
			name:     "wraps write error when context is active",
			ctx:      t.Context(),
			writeErr: writeErr,
			waitErr:  waitErr,
			wantIs:   writeErr,
			wantSub:  "write git cat-file batch input",
		},
		{
			name:     "maps write error to context error when context is canceled",
			ctx:      canceledCtx,
			writeErr: writeErr,
			wantIs:   context.Canceled,
		},
		{
			name:      "wraps wait error with stderr when context is active",
			ctx:       t.Context(),
			waitErr:   waitErr,
			stderrMsg: "  fatal: bad object\n",
			wantIs:    waitErr,
			wantSub:   "fatal: bad object",
		},
		{
			name:    "wraps wait error without stderr when context is active",
			ctx:     t.Context(),
			waitErr: waitErr,
			wantIs:  waitErr,
			wantSub: "git cat-file --batch",
		},
		{
			name:    "maps wait error to context error when context is canceled",
			ctx:     canceledCtx,
			waitErr: waitErr,
			wantIs:  context.Canceled,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := formatSniffBatchError(tc.ctx, tc.readErr, tc.writeErr, tc.waitErr, tc.stderrMsg)
			if tc.wantNil {
				if got != nil {
					t.Fatalf("expected nil, got %v", got)
				}
				return
			}
			if got == nil {
				t.Fatalf("expected error %v, got nil", tc.wantIs)
			}
			if !errors.Is(got, tc.wantIs) {
				t.Fatalf("expected errors.Is(%v, %v)", got, tc.wantIs)
			}
			if tc.wantSub != "" && !strings.Contains(got.Error(), tc.wantSub) {
				t.Fatalf("expected %q to contain %q", got.Error(), tc.wantSub)
			}
		})
	}
}

func initLargeBlobTestRepo(t *testing.T) (repoDir, largeSHA string, largeSize int64) {
	t.Helper()

	repoDir = t.TempDir()
	runDeadlockTestGit(t, repoDir, nil, "init")

	// Exceed common 64 KiB pipe buffers so an unread response blocks git cat-file.
	payload := bytes.Repeat([]byte("// padding line for batch stream test\n"), 7000)
	largeSHA = strings.TrimSpace(runDeadlockTestGit(t, repoDir, payload, "hash-object", "-w", "--stdin"))
	if len(largeSHA) < 40 {
		t.Fatalf("unexpected git hash-object output: %q", largeSHA)
	}
	return repoDir, largeSHA, int64(len(payload))
}

func runDeadlockTestGit(t *testing.T, dir string, stdin []byte, args ...string) string {
	t.Helper()

	fullArgs := append([]string{"-C", dir}, args...)
	cmd := exec.CommandContext(t.Context(), "git", fullArgs...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("git %v failed: %v\nstderr: %s", args, err, stderr.String())
	}
	return stdout.String()
}
