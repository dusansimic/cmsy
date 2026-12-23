package isolate

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/unix"
)

// landlockABI is the version of Landlock of the kernel, or 0 without Landlock.
func landlockABI() int {
	n, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if errno != 0 {
		return 0
	}
	return int(n)
}

// The rights on files.
const (
	readFile = unix.LANDLOCK_ACCESS_FS_READ_FILE
	readDir  = readFile | unix.LANDLOCK_ACCESS_FS_READ_DIR
	execute  = readDir | unix.LANDLOCK_ACCESS_FS_EXECUTE
	// A program can write files and folders, but no links, devices, pipes or
	// sockets, which the server could follow.
	writeDir = readDir | unix.LANDLOCK_ACCESS_FS_WRITE_FILE | unix.LANDLOCK_ACCESS_FS_TRUNCATE |
		unix.LANDLOCK_ACCESS_FS_MAKE_REG | unix.LANDLOCK_ACCESS_FS_MAKE_DIR |
		unix.LANDLOCK_ACCESS_FS_REMOVE_FILE | unix.LANDLOCK_ACCESS_FS_REMOVE_DIR
)

// ruleset is all that Landlock stops with the version abi. What a rule does not
// allow is refused.
func ruleset(abi int) unix.LandlockRulesetAttr {
	// The rights of version 1.
	attr := unix.LandlockRulesetAttr{Handled_access_fs: unix.LANDLOCK_ACCESS_FS_MAKE_SYM<<1 - 1}
	if abi >= 2 {
		attr.Handled_access_fs |= unix.LANDLOCK_ACCESS_FS_REFER
	}
	if abi >= 3 {
		attr.Handled_access_fs |= unix.LANDLOCK_ACCESS_FS_TRUNCATE
	}
	if abi >= 4 {
		// No rule for the network follows, so no port is allowed.
		attr.Handled_access_net = unix.LANDLOCK_ACCESS_NET_BIND_TCP | unix.LANDLOCK_ACCESS_NET_CONNECT_TCP
	}
	if abi >= 5 {
		attr.Handled_access_fs |= unix.LANDLOCK_ACCESS_FS_IOCTL_DEV
	}
	if abi >= 6 {
		attr.Scoped = unix.LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET | unix.LANDLOCK_SCOPE_SIGNAL
	}
	if abi >= 9 {
		attr.Handled_access_fs |= unix.LANDLOCK_ACCESS_FS_RESOLVE_UNIX
	}
	if abi >= 10 {
		attr.Handled_access_net |= unix.LANDLOCK_ACCESS_NET_BIND_UDP | unix.LANDLOCK_ACCESS_NET_CONNECT_SEND_UDP
	}
	return attr
}

// rules are the only files that the program can use.
func rules(program, dir string) map[string]uint64 {
	out := map[string]uint64{
		// The programs and libraries of the system.
		"/usr": execute, "/lib": execute, "/lib64": execute, "/bin": execute,
		// What the loader of programs and the libraries of vips read.
		"/etc/ld.so.cache": readFile, "/etc/ld.so.preload": readFile, "/etc/fonts": readDir,
		"/sys/devices/system/cpu": readDir,
		"/dev/null":               readFile | unix.LANDLOCK_ACCESS_FS_WRITE_FILE,
		"/dev/zero":               readFile, "/dev/urandom": readFile,
		dir: writeDir,
	}
	if resolved, err := filepath.EvalSymlinks(program); err == nil {
		program = resolved
	}
	folder := filepath.Dir(program)
	out[folder] = execute
	// A conda environment, for example from mise, has its libraries next to the
	// folder of the program.
	if prefix := filepath.Dir(folder); isDir(filepath.Join(prefix, "conda-meta")) {
		out[prefix] = execute
	}
	return out
}

func isDir(path string) bool {
	info, err := os.Stat(path) //nolint:gosec // next to the program that the server gives
	return err == nil && info.IsDir()
}

// restrictFiles applies Landlock to this thread. A kernel without Landlock
// gives no error, and the server warns at its start.
func restrictFiles(program, dir string) error {
	abi := landlockABI()
	if abi < 1 {
		return nil
	}
	attr := ruleset(abi)
	fd, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET,
		uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0) //nolint:gosec // the kernel needs the address
	if errno != 0 {
		return fmt.Errorf("make the Landlock rules: %w", errno)
	}
	defer func() { _ = unix.Close(int(fd)) }()
	for path, rights := range rules(program, dir) {
		if err := allow(int(fd), path, rights&attr.Handled_access_fs); err != nil {
			return fmt.Errorf("allow %s: %w", path, err)
		}
	}
	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, fd, 0, 0); errno != 0 {
		return fmt.Errorf("apply the Landlock rules: %w", errno)
	}
	return nil
}

// allow adds one rule. A path that does not exist needs no rule.
func allow(ruleset int, path string, rights uint64) error {
	file, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(file) }()
	var stat unix.Stat_t
	if err := unix.Fstat(file, &stat); err != nil {
		return err
	}
	// A rule for a file cannot have the rights of a folder.
	if stat.Mode&unix.S_IFMT != unix.S_IFDIR {
		rights &= unix.LANDLOCK_ACCESS_FS_EXECUTE | unix.LANDLOCK_ACCESS_FS_WRITE_FILE |
			unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_TRUNCATE |
			unix.LANDLOCK_ACCESS_FS_IOCTL_DEV
	}
	beneath := unix.LandlockPathBeneathAttr{Allowed_access: rights, Parent_fd: int32(file)} //nolint:gosec // a file descriptor
	_, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(ruleset), unix.LANDLOCK_RULE_PATH_BENEATH,
		uintptr(unsafe.Pointer(&beneath)), 0, 0, 0) //nolint:gosec // the kernel needs the address
	if errno != 0 {
		return errno
	}
	return nil
}
