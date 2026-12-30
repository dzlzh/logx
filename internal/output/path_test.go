package output

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

func requireLink(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		return
	}
	const privilegeNotHeld = syscall.Errno(1314)
	if errors.Is(err, errors.ErrUnsupported) || errors.Is(err, os.ErrPermission) ||
		(runtime.GOOS == "windows" && errors.Is(err, privilegeNotHeld)) {
		t.Skipf("links unavailable on this filesystem: %v", err)
	}
	t.Fatal(err)
}

func aliasesFromWorkingDir(t *testing.T, path string) []string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(filepath.VolumeName(path), filepath.VolumeName(wd)) {
		t.Log("relative alias unavailable across volumes")
		return []string{path}
	}
	rel, err := filepath.Rel(wd, path)
	if err != nil {
		t.Fatal(err)
	}
	return []string{path, rel}
}

func TestRejectPathConflictsBeforeCreatingDirectories(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "new")
	path := filepath.Join(root, "app.log")
	// The Windows temporary directory can contain a short name even
	// when the new directory and log file do not exist yet.
	parent, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := resolvePath(path); err != nil || got != filepath.Join(parent, "new", "app.log") {
		t.Fatalf("expected canonical parent %q, got %q, err = %v", parent, got, err)
	}
	for _, alias := range aliasesFromWorkingDir(t, path) {
		checkConflict(t, path, alias)
	}
	for _, pair := range [][2]string{
		{path, root + "/../new/app.log"},
		{path, filepath.Join(path, "worker.log")}, {filepath.Join(path, "worker.log"), path},
	} {
		checkConflict(t, pair[0], pair[1])
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("created directory before validation, err = %v", err)
	}
}

func TestCaseAliases(t *testing.T) {
	dir := t.TempDir()
	lower, upper := filepath.Join(dir, "app"), filepath.Join(dir, "APP")
	if runtime.GOOS == "windows" {
		checkConflict(t, lower, upper)
		checkConflict(t, lower, upper+".GZ")
	}
	put(t, lower, "data")
	if _, err := os.Stat(upper); err == nil {
		checkConflict(t, lower, upper)
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	} else if runtime.GOOS != "windows" {
		if _, err := Prepare([]Config{{Type: "file", Path: lower}, {Type: "file", Path: upper}}); err != nil {
			t.Fatalf("distinct names on a case-sensitive volume: %v", err)
		}
	}
}

func checkConflict(t *testing.T, a, b string) {
	t.Helper()
	var g Group
	err := openGroup(&g, []Config{{Type: "file", Path: a}, {Type: "stderr"}, {Type: "file", Path: b}})
	if err == nil {
		_ = g.Close()
		t.Fatalf("accepted conflicting paths %q and %q", a, b)
	}
	for _, s := range []string{"0 (" + strconv.Quote(a) + ")", "2 (" + strconv.Quote(b) + ")"} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("expected %q in %v", s, err)
		}
	}
}

func TestBackupNameConflicts(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "missing")
	path := filepath.Join(root, "app")
	checkConflict(t, path, path+".gz")
	checkConflict(t, path+".gz", path)
	wantMissing(t, root)

	// app.log.gz rotates as app.log-<time>.gz, distinct from the
	// compressed backups of app.log, which end in <time>.log.gz.
	var g Group
	configs := []Config{
		{Type: "file", Path: path + ".log", Compress: true},
		{Type: "file", Path: path + ".log.gz"},
		{Type: "file", Path: filepath.Join(root, "error.log")},
		{Type: "file", Path: filepath.Join(dir, "other", "app.log")},
	}
	if err := openGroup(&g, configs); err != nil {
		t.Fatal(err)
	}
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	for _, cfg := range configs {
		wantMissing(t, cfg.Path)
	}
}

func TestResolveLinkBeforeParentWithMissingLeaf(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	child := filepath.Join(target, "child")
	if err := os.MkdirAll(child, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "alias")
	requireLink(t, os.Symlink(child, link))
	path := filepath.Join(target, "new", "app")
	for _, prefix := range aliasesFromWorkingDir(t, link) {
		checkConflict(t, prefix+"/../new/app", path)
		checkConflict(t, path+".gz", prefix+"/../new/app")
	}
	wantMissing(t, filepath.Dir(path))
	wantMissing(t, filepath.Join(dir, "new"))

	loop := filepath.Join(dir, "loop")
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	if _, err := resolvePath(loop + "/../app"); err == nil {
		t.Error("accepted symlink loop before ..")
	}
}

func TestFileAliases(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Run("symlinks", func(t *testing.T) {
		link := filepath.Join(dir, "alias")
		requireLink(t, os.Symlink(dir, link))
		checkConflict(t, path, filepath.Join(link, "app.log"))
		checkConflict(t, filepath.Join(dir, "new", "file.log"), filepath.Join(link, "new", "file.log"))
		fileLink := filepath.Join(dir, "alias.log")
		if err := os.Symlink(path, fileLink); err != nil {
			t.Fatal(err)
		}
		checkConflict(t, path, fileLink)
	})
	t.Run("hard links", func(t *testing.T) {
		hard := filepath.Join(dir, "hard.log")
		requireLink(t, os.Link(path, hard))
		checkConflict(t, path, hard)
	})
}

func TestInvalidPaths(t *testing.T) {
	dir := t.TempDir()
	if _, err := resolvePath(dir + string(filepath.Separator)); err == nil {
		t.Fatal("directory accepted")
	}
	if _, err := resolvePath(filepath.Join(dir, "invalid\x00name")); err == nil {
		t.Fatal("NUL in path accepted")
	}
	block := filepath.Join(dir, "blocked")
	put(t, block, "file")
	bad := filepath.Join(block, "app.log")
	checkConflict(t, bad, block)
	for _, p := range []string{block + "/../app", dir + "/missing/.", dir + "/missing/.."} {
		if _, err := Prepare([]Config{{Type: "file", Path: p}}); err == nil {
			t.Errorf("accepted invalid file path %q", p)
		}
	}
	if _, err := openFile(fileOptions{Config: Config{Path: bad}}); err == nil {
		t.Fatal("expected MkdirAll failure")
	}
	t.Run("dangling link", func(t *testing.T) {
		requireLink(t, os.Symlink(filepath.Join(dir, "missing"), filepath.Join(dir, "dangling")))
		if _, err := resolvePath(filepath.Join(dir, "dangling", "child")); err == nil {
			t.Fatal("unresolvable symlink accepted")
		}
	})
}

func TestResolvedOutputPreservesConfiguredPath(t *testing.T) {
	dir := t.TempDir()
	alias := filepath.Join(dir, "alias")
	requireLink(t, os.Symlink(dir, alias))
	path := filepath.Join(alias, "new", "app.log")
	var g Group
	if err := openGroup(&g, []Config{{Type: "file", Path: path}}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Write([]byte("entry")); err != nil {
		t.Fatal(err)
	}
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	if got := g.Stats()[0].Path; got != path {
		t.Errorf("configured path became %s", got)
	}
	wantFile(t, filepath.Join(dir, "new", "app.log"), "entry")
}
