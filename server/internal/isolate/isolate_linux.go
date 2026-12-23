package isolate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// hidden is the first argument of the hidden command. No user types it.
const hidden = "cmsy:isolate"

const noFollow = syscall.O_NOFOLLOW | syscall.O_NONBLOCK

// The hidden command works in each program that has this package, also in a
// test program. It runs before main and never returns.
func init() {
	if len(os.Args) > 1 && os.Args[1] == hidden {
		err := enter(os.Args[2:])
		fmt.Fprintln(os.Stderr, "isolate:", err)
		os.Exit(setupExit)
	}
}

func command(ctx context.Context, run Run) *exec.Cmd {
	args := append([]string{
		hidden, run.Dir,
		strconv.FormatUint(run.Limits.Memory, 10),
		strconv.FormatUint(run.Limits.File, 10),
		strconv.FormatUint(run.Limits.CPU, 10),
		run.Path,
	}, run.Args...)
	// The path of this program, also after the file of the program changed.
	cmd := exec.CommandContext(ctx, "/proc/self/exe", args...) //nolint:gosec // the caller gives the program
	// The end of the time kills the process and all that it started.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	return cmd
}

// Missing tells which part of the isolation this system does not have. It is
// empty if all of it works.
func Missing() string {
	switch {
	case landlockABI() < 1:
		return "the kernel has no Landlock, or the system does not allow it"
	case !hasSeccomp():
		return "seccomp filters do not work on this system"
	}
	return ""
}

func hasSeccomp() bool {
	// A kernel with filters reads the address 0 and fails with EFAULT.
	_, _, errno := unix.Syscall(unix.SYS_PRCTL, unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER, 0)
	return auditArch != 0 && errno == unix.EFAULT
}

// enter limits this thread and then replaces the process with the program. The
// new program gets the limits of this thread.
func enter(args []string) error {
	runtime.LockOSThread()
	if len(args) < 5 {
		return errors.New("arguments are missing")
	}
	dir, path, programArgs := args[0], args[4], args[5:]
	var limits [3]uint64
	for i := range limits {
		n, err := strconv.ParseUint(args[1+i], 10, 64)
		if err != nil {
			return fmt.Errorf("read a limit: %w", err)
		}
		limits[i] = n
	}
	// Necessary for Landlock and seccomp without the rights of root.
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("set no_new_privs: %w", err)
	}
	// The program gets only the three standard files. The others close when the
	// program starts.
	if err := closeOnExec(); err != nil {
		return err
	}
	if err := restrictFiles(path, dir); err != nil {
		return err
	}
	filter := seccompFilter(os.Getpid())
	useSeccomp := hasSeccomp()
	for _, l := range []struct {
		resource int
		value    uint64
	}{
		{unix.RLIMIT_FSIZE, limits[1]},
		{unix.RLIMIT_CPU, limits[2]},
		{unix.RLIMIT_CORE, 0},
		// Last, because this process also uses memory.
		{unix.RLIMIT_AS, limits[0]},
	} {
		if err := unix.Setrlimit(l.resource, &unix.Rlimit{Cur: l.value, Max: l.value}); err != nil {
			return fmt.Errorf("set a limit: %w", err)
		}
	}
	if useSeccomp {
		program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]} //nolint:gosec // a short list
		_, _, errno := unix.Syscall(unix.SYS_PRCTL, unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER,
			uintptr(unsafe.Pointer(&program))) //nolint:gosec // the kernel needs the address
		if errno != 0 {
			return fmt.Errorf("set the seccomp filter: %w", errno)
		}
	}
	//nolint:gosec // the server gives the program
	return fmt.Errorf("start %s: %w", path, syscall.Exec(path, append([]string{path}, programArgs...), os.Environ()))
}

func closeOnExec() error {
	err := unix.CloseRange(3, ^uint(0)>>1, unix.CLOSE_RANGE_CLOEXEC)
	if err == nil {
		return nil
	}
	// A kernel before 5.11.
	open, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		return fmt.Errorf("list the open files: %w", err)
	}
	for _, e := range open {
		if fd, err := strconv.Atoi(e.Name()); err == nil && fd > 2 {
			unix.CloseOnExec(fd)
		}
	}
	return nil
}
