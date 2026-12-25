package eventcheck

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestStrictLow_OversizedGoModAndParentGoModErrors(t *testing.T) {
	t.Parallel()

	oversizedMod := "module example.com/huge\n\n// " + strings.Repeat("a", maxGoModBytes) + "\n"

	t.Run("disk_and_git_error_on_oversized_go_mod", func(t *testing.T) {
		t.Parallel()

		repo := t.TempDir()
		runStrictGit(t, repo, "init", "-b", "main")
		runStrictGit(t, repo, "config", "user.email", "test@eventsalsa.dev")
		runStrictGit(t, repo, "config", "user.name", "Test")
		runStrictGit(t, repo, "config", "commit.gpgsign", "false")
		mustWriteStrictFile(t, repo, "go.mod", oversizedMod)
		mustWriteStrictFile(t, repo, "internal/orders/domain/events/v1/e.go", "package v1\ntype Created struct{}\n")
		runStrictGit(t, repo, "add", ".")
		runStrictGit(t, repo, "commit", "-m", "oversized go.mod")

		if _, err := CheckDir(repo); err == nil || !strings.Contains(err.Error(), "exceeds maximum file size") {
			t.Fatalf("CheckDir oversized go.mod err = %v, want max file size error", err)
		}
		if _, err := Check(Options{Dir: repo, Against: "main"}); err == nil || !strings.Contains(err.Error(), "exceeds maximum file size") {
			t.Fatalf("Check git oversized go.mod err = %v, want max file size error", err)
		}
	})

	t.Run("collectParentGoMods_propagates_oversized_and_open_errors", func(t *testing.T) {
		t.Parallel()

		parent := t.TempDir()
		child := filepath.Join(parent, "svc")
		mustWriteStrictFile(t, parent, "go.mod", oversizedMod)
		if err := os.MkdirAll(child, 0o750); err != nil {
			t.Fatalf("mkdir child: %v", err)
		}
		var collector sniffCollector
		if err := collectParentGoMods(child, &collector); err == nil || !strings.Contains(err.Error(), "exceeds maximum file size") {
			t.Fatalf("collectParentGoMods oversized err = %v, want max file size error", err)
		}

		if os.Geteuid() != 0 {
			restrictedParent := t.TempDir()
			restrictedChild := filepath.Join(restrictedParent, "svc")
			mustWriteStrictFile(t, restrictedParent, "go.mod", "module example.com/parent\n")
			if err := os.MkdirAll(restrictedChild, 0o750); err != nil {
				t.Fatalf("mkdir restrictedChild: %v", err)
			}
			// Remove read/exec permission on parent so os.Stat or os.OpenRoot fails.
			// #nosec G302 -- intentional unreadable directory for permission-error test
			if err := os.Chmod(restrictedParent, 0o000); err != nil {
				t.Fatalf("chmod parent: %v", err)
			}
			t.Cleanup(func() {
				if cErr := os.Chmod(restrictedParent, 0o700); cErr != nil {
					t.Errorf("restore chmod parent: %v", cErr)
				}
			})
			var c2 sniffCollector
			if err := collectParentGoMods(restrictedChild, &c2); err == nil {
				t.Fatal("expected collectParentGoMods error on unreadable parent")
			}
		}
	})
}

func TestStrictLow_EmbeddedStructMaxDepthError(t *testing.T) {
	t.Parallel()

	var b strings.Builder
	b.WriteString("package v1\n")
	for i := 0; i <= maxTypeDepth+2; i++ {
		if i == 0 {
			b.WriteString("type L0 struct {\n\tLeaf string `json:\"leaf\"`\n}\n")
			continue
		}
		fmt.Fprintf(&b, "type L%d struct {\n\tL%d\n}\n", i, i-1)
	}
	fmt.Fprintf(&b, "type DeepEvent struct {\n\tL%d\n}\n", maxTypeDepth+2)

	dir := t.TempDir()
	mustWriteStrictFile(t, dir, "go.mod", "module example.com/deep\n")
	mustWriteStrictFile(t, dir, "internal/orders/domain/events/v1/deep.go", b.String())

	_, err := CheckDir(dir)
	if err == nil || !strings.Contains(err.Error(), "exceeds maximum depth") {
		t.Fatalf("CheckDir deep embedded struct err = %v, want maximum depth error", err)
	}
}

func TestStrictLow_GitEscapeAndAncestorErrors(t *testing.T) {
	t.Parallel()

	t.Run("computeRepoRelPrefix_rejects_escape", func(t *testing.T) {
		t.Parallel()

		repo := t.TempDir()
		outside := t.TempDir()
		if _, err := computeRepoRelPrefix(repo, outside); err == nil || !strings.Contains(err.Error(), "outside git repository") {
			t.Fatalf("computeRepoRelPrefix escape err = %v, want outside git repository error", err)
		}
	})

	t.Run("check_rejects_outside_headDir_without_subdir_and_allows_explicit_subdir", func(t *testing.T) {
		t.Parallel()

		repo := t.TempDir()
		runStrictGit(t, repo, "init", "-b", "main")
		runStrictGit(t, repo, "config", "user.email", "test@eventsalsa.dev")
		runStrictGit(t, repo, "config", "user.name", "Test")
		runStrictGit(t, repo, "config", "commit.gpgsign", "false")
		evSrc := "package v1\ntype OrderCreated struct {\n\tOrderID string `json:\"order_id\"`\n}\n"
		mustWriteStrictFile(t, repo, "v1/order_created.go", evSrc)
		runStrictGit(t, repo, "add", ".")
		runStrictGit(t, repo, "commit", "-m", "baseline")

		outsideHead := t.TempDir()
		mustWriteStrictFile(t, outsideHead, "v1/order_created.go", evSrc)

		_, err := Check(Options{
			Dir:     outsideHead,
			Against: filepath.Join(repo, ".git") + "#branch=main",
		})
		if err == nil || !strings.Contains(err.Error(), "outside git repository") {
			t.Fatalf("Check outside headDir without subdir err = %v, want outside git repository error", err)
		}

		vs, err := Check(Options{
			Dir:     outsideHead,
			Against: filepath.Join(repo, ".git") + "#branch=main,subdir=.",
		})
		if err != nil || len(vs) != 0 {
			t.Fatalf("Check outside headDir with subdir=. got vs=%+v err=%v, want empty nil", vs, err)
		}
	})

	t.Run("listAncestorGitGoMods_propagates_git_error", func(t *testing.T) {
		t.Parallel()

		repo := t.TempDir()
		runStrictGit(t, repo, "init", "-b", "main")
		_, err := listAncestorGitGoMods(context.Background(), repo, "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef", "services/orders")
		if err == nil || !strings.Contains(err.Error(), "ls-tree ancestor go.mod") {
			t.Fatalf("listAncestorGitGoMods bad tree err = %v, want ls-tree ancestor go.mod error", err)
		}
	})

	t.Run("listAncestorGitGoMods_rejects_oversized_ancestor_go_mod", func(t *testing.T) {
		t.Parallel()

		repo := t.TempDir()
		runStrictGit(t, repo, "init", "-b", "main")
		runStrictGit(t, repo, "config", "user.email", "test@eventsalsa.dev")
		runStrictGit(t, repo, "config", "user.name", "Test")
		runStrictGit(t, repo, "config", "commit.gpgsign", "false")
		mustWriteStrictFile(t, repo, "go.mod", "module example.com/root\n\n// "+strings.Repeat("x", maxGoModBytes)+"\n")
		mustWriteStrictFile(t, repo, "svc/internal/orders/domain/events/v1/e.go", "package v1\ntype E struct{}\n")
		runStrictGit(t, repo, "add", ".")
		runStrictGit(t, repo, "commit", "-m", "oversized ancestor go.mod")

		_, err := listAncestorGitGoMods(context.Background(), repo, "HEAD^{tree}", "svc")
		if err == nil || !strings.Contains(err.Error(), "exceeds maximum file size") {
			t.Fatalf("listAncestorGitGoMods oversized err = %v, want max file size error", err)
		}
	})
}

func TestStrictLow_SniffStrictness(t *testing.T) {
	t.Parallel()

	t.Run("rejects_syntax_broken_generated_file", func(t *testing.T) {
		t.Parallel()

		var c sniffCollector
		err := c.inspectGoFile("internal/orders/store/event_mapping.gen.go", []byte("// Code generated by eventmap-gen. DO NOT EDIT.\npackage store\nfunc broken(\n"))
		if err == nil || !strings.Contains(err.Error(), "parse generated file") {
			t.Fatalf("inspectGoFile broken generated err = %v, want parse generated file error", err)
		}
	})

	t.Run("ignores_banner_inside_string_literal", func(t *testing.T) {
		t.Parallel()

		src := []byte("package doc\nconst note = \"example // Code generated by eventmap-gen\"\nfunc broken(\n")
		if hasEventmapGeneratedBanner(src) {
			t.Fatal("hasEventmapGeneratedBanner must ignore mid-line string literal")
		}
		var c sniffCollector
		if err := c.inspectGoFile("internal/doc/note.go", src); err != nil {
			t.Fatalf("inspectGoFile mid-line literal err = %v, want nil", err)
		}
	})

	t.Run("rejects_unresolved_qualifier_in_FieldCodec", func(t *testing.T) {
		t.Parallel()

		src := []byte(`// Code generated by eventmap-gen. DO NOT EDIT.
package store
import "eventsalsa.dev/store"
type FieldCodec[D any, E any, V any] struct{}
type CustomCodecs[D any] struct {
	OrderEmail FieldCodec[D, unknownpkg.OrderCreated, string]
}
var _ store.Event
`)
		var c sniffCollector
		err := c.inspectGoFile("internal/orders/store/event_mapping.gen.go", src)
		if err == nil || !strings.Contains(err.Error(), `unresolved event package qualifier "unknownpkg"`) {
			t.Fatalf("inspectGoFile unresolved qualifier err = %v, want unresolved qualifier error", err)
		}
	})

	t.Run("rejects_unresolved_custom_codec_root_dir", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		mustWriteStrictFile(t, dir, "go.mod", "module example.com/svc\n")
		mustWriteStrictFile(t, dir, "internal/orders/domain/events/v1/order.go", "package v1\ntype OrderCreated struct {\n\tEmail string `json:\"email\"`\n}\n")
		mustWriteStrictFile(t, dir, "internal/orders/store/event_mapping.gen.go", `// Code generated by eventmap-gen. DO NOT EDIT.
package store
import (
	"eventsalsa.dev/store"
	ev "example.com/svc/internal/orders/domain/events/v1"
	ext "github.com/other/mod/events/v1"
)
type FieldCodec[D any, E any, V any] struct{}
type CustomCodecs[D any] struct {
	OrderCreatedEmail FieldCodec[D, ext.OrderCreated, string]
}
var _ = ev.OrderCreated{}
var _ store.Event
`)
		_, err := CheckDir(dir)
		if err == nil || !strings.Contains(err.Error(), "unresolved event root directory") {
			t.Fatalf("CheckDir unresolved custom codec root dir err = %v, want unresolved event root directory error", err)
		}
	})

	t.Run("requires_exact_field_name_or_wire_key_match", func(t *testing.T) {
		t.Parallel()

		ge := &EventInfo{Name: "OrderCreated", Version: 1}
		gf := &FieldInfo{Name: "EmailAddress", WireKey: "email_addr"}

		if matchesCustomSpec(&customFieldSpec{eventName: "OrderCreated", fieldName: "email_address"}, ge, gf) {
			t.Fatal("matchesCustomSpec must reject fuzzy match email_address != EmailAddress/email_addr")
		}
		if !matchesCustomSpec(&customFieldSpec{eventName: "OrderCreated", fieldName: "EmailAddress"}, ge, gf) {
			t.Fatal("matchesCustomSpec must accept exact Go field name match")
		}
		if !matchesCustomSpec(&customFieldSpec{eventName: "OrderCreated", fieldName: "email_addr"}, ge, gf) {
			t.Fatal("matchesCustomSpec must accept exact wire key match")
		}

		fuzzyCF := &customCodecField{
			eventName:     "OrderCreated",
			eventVersion:  1,
			fieldDeclName: "OrderCreatedV1Email_Address",
		}
		if matchesCustomCodecField(fuzzyCF, "", ge, gf) {
			t.Fatal("matchesCustomCodecField must reject fuzzy match Email_Address != EmailAddress/email_addr")
		}
		exactCF := &customCodecField{
			eventName:     "OrderCreated",
			eventVersion:  1,
			fieldDeclName: "OrderCreatedV1EmailAddress",
		}
		if !matchesCustomCodecField(exactCF, "", ge, gf) {
			t.Fatal("matchesCustomCodecField must accept exact Go field name match")
		}
		exactTagCF := &customCodecField{
			eventName:     "OrderCreated",
			eventVersion:  1,
			fieldDeclName: "OrderCreatedV1Custom",
			tagWireKey:    "email_addr",
		}
		if !matchesCustomCodecField(exactTagCF, "", ge, gf) {
			t.Fatal("matchesCustomCodecField must accept exact json tag wire key match")
		}
	})
}

func mustWriteStrictFile(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		t.Fatalf("mkdir %s: %v", p, err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
}

func runStrictGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
}
