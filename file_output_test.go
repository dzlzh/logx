package logx_test

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/dzlzh/logx"
)

func TestOverlappingBackups(t *testing.T) {
	bothBackends(t, func(t *testing.T, backend string) {
		dir := t.TempDir()
		a := logx.OutputConfig{Type: "file", Path: filepath.Join(dir, "app"), MaxBackups: 1}
		b := logx.OutputConfig{Type: "file", Path: a.Path + ".gz", MaxSize: 1, MaxAge: -1, MaxBackups: -1}
		rt := logx.MustNew(logx.Config{Backend: backend, Outputs: []logx.OutputConfig{b}})
		body := strings.Repeat("x", 1<<19)
		for i := 0; i < 3; i++ {
			rt.Logger().Info("rotate", "body", body)
		}
		if err := rt.Close(); err != nil {
			t.Fatal(err)
		}
		archives, err := filepath.Glob(filepath.Join(dir, "app-*.gz"))
		if err != nil || len(archives) != 2 {
			t.Fatalf("archives = %v, err = %v", archives, err)
		}
		rt, err = logx.New(logx.Config{Backend: backend, Outputs: []logx.OutputConfig{a, b}})
		if err == nil {
			rt.Logger().Info("trigger retention")
			_ = rt.Close()
			t.Error("accepted overlapping backup names")
		}
		for _, name := range archives {
			if _, err := os.Stat(name); err != nil {
				t.Errorf("lost an existing backup: %v", err)
			}
		}
	})
}

func TestSymlinkBeforeDotDot(t *testing.T) {
	bothBackends(t, func(t *testing.T, backend string) {
		dir := t.TempDir()
		nested := filepath.Join(dir, "actual", "nested")
		if err := os.MkdirAll(nested, 0700); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(dir, "alias")
		if err := os.Symlink(nested, link); err != nil {
			const privilegeNotHeld = syscall.Errno(1314)
			if errors.Is(err, errors.ErrUnsupported) || errors.Is(err, os.ErrPermission) ||
				(runtime.GOOS == "windows" && errors.Is(err, privilegeNotHeld)) {
				t.Skipf("symlinks unavailable: %v", err)
			}
			t.Fatal(err)
		}
		// Joining these components would already erase the link.
		path := link + "/../audit.log"
		target := filepath.Join(dir, "actual", "audit.log")
		if err := os.WriteFile(target, []byte("seed\n"), 0600); err != nil {
			t.Fatal(err)
		}
		rt := logx.MustNew(logx.Config{Backend: backend, Outputs: []logx.OutputConfig{{Type: "file", Path: path}}})
		rt.Logger().Info("appended")
		if err := rt.Close(); err != nil {
			t.Fatal(err)
		}
		if got := rt.OutputStats()[0].Path; got != path {
			t.Fatalf("reported path = %q", got)
		}
		data, err := os.ReadFile(target)
		if err != nil || !bytes.HasPrefix(data, []byte("seed\n")) || !bytes.Contains(data, []byte("appended")) {
			t.Fatalf("configured file = %q, err = %v", data, err)
		}
	})
}

func TestLegacyBackupTimeZones(t *testing.T) {
	// Each child gets its own local zone, independent of the test runner.
	zone := os.Getenv("LOGX_TEST_ZONE")
	if zone == "" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"UTC", "Asia/Shanghai", "America/New_York", "Australia/Lord_Howe"} {
			t.Run(name, func(t *testing.T) {
				cmd := exec.Command(exe, "-test.run=^TestLegacyBackupTimeZones$")
				cmd.Env = append(os.Environ(), "LOGX_TEST_ZONE="+name, "TZ="+name)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%v\n%s", err, out)
				}
			})
		}
		return
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	time.Local = loc
	after := time.Date(2026, 11, 1, 6, 0, 0, 0, time.UTC)
	if zone == "Australia/Lord_Howe" {
		after = time.Date(2026, 4, 4, 15, 0, 0, 0, time.UTC)
	}
	bothBackends(t, func(t *testing.T, backend string) {
		dir := t.TempDir()
		for i, instant := range []time.Time{after.Add(-time.Minute), after} {
			file := filepath.Join(dir, "app-"+instant.Local().Format("2006-01-02T15-04-05.000")+".log")
			if err := os.WriteFile(file, []byte(strconv.Itoa(i)), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(file, instant, instant); err != nil {
				t.Fatal(err)
			}
		}
		rt := logx.MustNew(logx.Config{Backend: backend, Outputs: []logx.OutputConfig{
			{Type: "file", Path: filepath.Join(dir, "app.log"), MaxBackups: 1, MaxAge: -1},
		}})
		rt.Logger().Info("trigger retention")
		if err := rt.Close(); err != nil {
			t.Fatal(err)
		}
		files, err := filepath.Glob(filepath.Join(dir, "app-*.log"))
		if err != nil || len(files) != 1 {
			t.Fatalf("archives = %v, err = %v", files, err)
		}
		if data, err := os.ReadFile(files[0]); err != nil || string(data) != "1" {
			t.Fatalf("expected newest backup, kept %q, err = %v", data, err)
		}
	})
}
