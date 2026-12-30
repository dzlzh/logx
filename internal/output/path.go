package output

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Resolve links before processing the following "..". Calling Abs or Clean
// on the complete path would discard the link before we see its target.
func resolvePath(path string) (string, error) {
	if path == "" {
		return "", errors.New("file output requires path")
	}
	if base := filepath.Base(path); os.IsPathSeparator(path[len(path)-1]) || base == "." || base == ".." {
		return "", fmt.Errorf("log file path %q is a directory", path)
	}
	volume := filepath.VolumeName(path)
	rest := filepath.FromSlash(path[len(volume):])
	sep := string(filepath.Separator)
	base := volume + "."
	if strings.HasPrefix(rest, sep) {
		base = volume + sep
	}
	root, err := filepath.Abs(base)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	for rest != "" {
		var part string
		part, rest, _ = strings.Cut(rest, sep)
		switch part {
		case "", ".":
			continue
		case "..":
			resolved = filepath.Dir(resolved)
			continue
		}
		resolved = filepath.Join(resolved, part)
		info, err := os.Lstat(resolved)
		if errors.Is(err, os.ErrNotExist) {
			continue // The output directory may be created by Open.
		}
		if err != nil {
			return "", err
		}
		// On Windows, EvalSymlinks also expands short names (e.g. RUNNER~1).
		// Normalize existing components on both sides of a link before a
		// missing child makes it impossible to resolve the complete path.
		link := info.Mode()&os.ModeSymlink != 0
		if link || runtime.GOOS == "windows" {
			resolved, err = filepath.EvalSymlinks(resolved)
			if err != nil {
				return "", err
			}
		}
		if link {
			info, err = os.Stat(resolved)
			if err != nil {
				return "", err
			}
		}
		if rest != "" && !info.IsDir() {
			// Retain the offending path so Prepare can report both outputs
			// when this parent is itself a configured log file.
			return resolved + sep + rest, fmt.Errorf("%q is not a directory", resolved)
		}
	}
	return resolved, nil
}

func pathKey(path string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}

// One runtime must never rotate or remove one of its own active paths.
type activePaths map[string]bool

// Destinations holds the validated, resolved output paths for one runtime.
type Destinations struct {
	configs []Config
	paths   []string
	active  activePaths
}

type fileIdentity struct {
	key     string
	info    os.FileInfo
	backups backupNames
}

func (f fileIdentity) conflicts(other fileIdentity) bool {
	sep := string(filepath.Separator)
	return f.key == other.key || strings.HasPrefix(f.key, other.key+sep) ||
		strings.HasPrefix(other.key, f.key+sep) || f.backups.overlaps(other.backups) ||
		(f.info != nil && other.info != nil && os.SameFile(f.info, other.info))
}

// Prepare checks the complete list without creating any directories or files.
func Prepare(configs []Config) (Destinations, error) {
	paths := make([]string, len(configs))
	active := make(activePaths)
	files := make([]fileIdentity, len(configs))
	var invalid error
	for i, cfg := range configs {
		switch cfg.Type {
		case "stdout", "stderr":
			continue
		case "file":
		default:
			return Destinations{}, fmt.Errorf("output %d: unknown log output %q", i, cfg.Type)
		}
		path, err := resolvePath(cfg.Path)
		var info os.FileInfo
		if err == nil {
			info, err = os.Stat(path)
			if errors.Is(err, os.ErrNotExist) {
				err = nil
			}
		}
		if err != nil {
			invalid = fmt.Errorf("output %d: %w", i, err)
			if path == "" {
				return Destinations{}, invalid
			}
		} else if info != nil && !info.Mode().IsRegular() {
			invalid = fmt.Errorf("output %d: %q is not a regular file", i, cfg.Path)
		}
		key := pathKey(path)
		file := fileIdentity{key: key, info: info, backups: namesFor(key)}
		for j, other := range files[:i] {
			if other.key != "" && file.conflicts(other) {
				return Destinations{}, fmt.Errorf("conflicting log outputs %d (%q) and %d (%q)", j, configs[j].Path, i, cfg.Path)
			}
		}
		paths[i], files[i] = path, file
		active[key] = true
	}
	if invalid != nil {
		return Destinations{}, invalid
	}
	return Destinations{configs: configs, paths: paths, active: active}, nil
}
