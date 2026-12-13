package database

import (
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

// DisablePermissionFix skips changing database file ownership and permissions.
var DisablePermissionFix bool

// FixPermissions ensures SQLite database files and their WAL/SHM artifacts
// are owned by the gowave service account and group-writable when executed as root.
func FixPermissions(databaseURL string) error {
	if DisablePermissionFix || os.Getenv("GOWAVE_KEEP_ROOT_DB") == "true" || os.Getenv("GOWAVE_KEEP_ROOT_DB") == "1" {
		return nil
	}
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return nil
	}
	if os.Geteuid() != 0 {
		return nil
	}
	if databaseURL == "" || databaseURL == ":memory:" || strings.HasPrefix(databaseURL, "file::memory:") ||
		strings.HasPrefix(databaseURL, "postgres://") || strings.HasPrefix(databaseURL, "postgresql://") {
		return nil
	}

	u, err := user.Lookup("gowave")
	if err != nil {
		// No gowave system user; nothing to chown to.
		return nil
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return nil
	}
	gid, err := strconv.Atoi(u.Gid)
	if err != nil || gid < 0 || int64(gid) >= 1<<32-1 {
		return nil
	}

	cleanPath := strings.TrimPrefix(databaseURL, "file:")
	if idx := strings.Index(cleanPath, "?"); idx != -1 {
		cleanPath = cleanPath[:idx]
	}

	absPath, err := filepath.Abs(cleanPath)
	if err != nil {
		return err
	}

	dir := filepath.Dir(absPath)
	base := filepath.Base(absPath)

	patterns := []string{
		filepath.Join(dir, base+"*"),
		filepath.Join(dir, "*.db*"),
		filepath.Join(dir, "*.sqlite*"),
	}

	seen := make(map[string]bool)
	for _, pattern := range patterns {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			continue
		}
		for _, file := range matches {
			if seen[file] {
				continue
			}
			seen[file] = true

			_ = fixRegularFilePermissions(file, uid, gid)
		}
	}

	// Ensure the database directory has group gowave and group write/execute
	// permissions if it is a dedicated install directory (like /opt/gowave).
	if !isForbiddenPermissionDir(dir) {
		_ = fixDirectoryPermissions(dir, gid)
	}

	return nil
}

// isForbiddenPermissionDir mirrors serviceunit/install.sh so broad system or
// user directories are never chowned/chmodded to group gowave.
func isForbiddenPermissionDir(dir string) bool {
	check := func(p string) bool {
		clean := strings.TrimRight(filepath.Clean(p), "/")
		switch clean {
		case "", "/bin", "/sbin", "/usr", "/usr/bin", "/usr/sbin",
			"/usr/local", "/usr/local/bin", "/etc", "/var", "/var/lib",
			"/tmp", "/opt", "/srv", "/home", "/root":
			return true
		}
		return strings.HasPrefix(clean, "/home/") || strings.HasPrefix(clean, "/root/")
	}
	if check(dir) {
		return true
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil && check(resolved) {
		return true
	}
	return false
}

// fixRegularFilePermissions opens the target with O_NOFOLLOW and applies
// fchown/fchmod on the file descriptor to avoid symlink TOCTOU races in
// group-writable (1770) install directories.
func fixRegularFilePermissions(path string, uid, gid int) error {
	f, err := os.OpenFile(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return err
	}
	if err := f.Chown(uid, gid); err != nil {
		return err
	}
	return f.Chmod(0o660)
}

func fixDirectoryPermissions(dir string, gid int) error {
	f, err := os.OpenFile(dir, syscall.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if stat, ok := fi.Sys().(*syscall.Stat_t); ok && fi.IsDir() {
		if int64(stat.Gid) != int64(gid) {
			if err := f.Chown(-1, gid); err != nil {
				return err
			}
		}
		// Preserve the sticky bit protecting root-owned code in the shared directory.
		return f.Chmod(fi.Mode() | 0o070)
	}
	return nil
}
