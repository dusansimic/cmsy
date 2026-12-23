package isolate

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// The test program is also the program that runs in isolation: with probeEnv it
// tries what the variables give and prints the results.
const probeEnv = "ISOLATE_PROBE"

// noTests stops a child from running the tests, also without its variables.
const noTests = "-test.run=^$"

func TestMain(m *testing.M) {
	// First: a process that a test started never runs the tests, so that no test
	// can start itself without an end.
	if os.Getenv(childEnv) != "" || os.Getenv(probeEnv) != "" {
		probe()
		return
	}
	os.Exit(m.Run())
}

// probe prints one line for each attempt: the name and the error, or ok.
func probe() {
	report := func(name string, err error) {
		result := "ok"
		var errno syscall.Errno
		switch {
		case errors.As(err, &errno):
			result = unix.ErrnoName(errno)
		case err != nil:
			result = err.Error()
		}
		fmt.Printf("%s: %s\n", name, result)
	}
	server := os.Getppid()
	outside := os.Getenv("OUTSIDE")
	_, err := os.ReadFile(outside) //nolint:gosec // the test gives the path
	report("read outside", err)
	_, err = os.ReadFile(fmt.Sprintf("/proc/%d/environ", server))
	report("read the environment of the server", err)
	_, err = os.ReadFile("/etc/passwd")
	report("read /etc/passwd", err)
	_, err = os.ReadDir(filepath.Dir(outside))
	report("list outside", err)
	report("write outside", os.WriteFile(outside+"-new", []byte("x"), 0o600)) //nolint:gosec // the test gives the path
	report("change outside", os.WriteFile(outside, []byte("x"), 0o600))       //nolint:gosec // the test gives the path
	report("write inside", os.WriteFile("inside", []byte("x"), 0o600))
	report("link inside", os.Symlink(outside, "link"))
	report("pipe inside", unix.Mkfifo("pipe", 0o600))
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(context.Background(), "tcp", os.Getenv("ADDRESS"))
	if err == nil {
		_ = conn.Close()
	}
	report("connect", err)
	_, err = unix.Socket(unix.AF_INET, unix.SOCK_DGRAM, 0)
	report("UDP socket", err)
	_, err = unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	report("unix socket", err)
	report("signal to the server", syscall.Kill(server, syscall.SIGCONT))
	report("signal to all", syscall.Kill(-1, 0))
	report("thread signal to the server", unix.Tgkill(server, server, 0))
	report("signal to itself", syscall.Kill(os.Getpid(), 0))
	// The attempts change nothing, also without isolation: this reads from a
	// process that is not traced, and the next ones only read limits.
	_, err = unix.PtracePeekData(server, 0, make([]byte, 1))
	report("ptrace", err)
	_, err = unix.ProcessVMReadv(server, nil, nil, 0)
	report("process_vm_readv", err)
	report("limits of the server", unix.Prlimit(server, unix.RLIMIT_NOFILE, nil, &unix.Rlimit{}))
	_, err = unix.PidfdOpen(server, 0)
	report("pidfd_open", err)
	report("new namespace", unix.Unshare(unix.CLONE_NEWUSER))
	report("new session", func() error { _, err := unix.Setsid(); return err }())
	// A program that only ends.
	process := exec.CommandContext(context.Background(), "/usr/bin/true")
	process.Env = []string{}
	report("new process", process.Run())
	_, _, errno := unix.Syscall(unix.SYS_IO_URING_SETUP, 1, 0, 0)
	report("io_uring", errno)
	_, err = unix.KeyctlGetKeyringID(unix.KEY_SPEC_SESSION_KEYRING, false)
	report("keyring", err)

	var open []int
	for fd := 3; fd < 1024; fd++ {
		// Files that this program opened close on a new program. An
		// inherited file does not.
		if flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err == nil && flags&unix.FD_CLOEXEC == 0 {
			open = append(open, fd)
		}
	}
	fmt.Printf("inherited files: %v\n", open)
	for _, limit := range []struct {
		name     string
		resource int
	}{{"memory", unix.RLIMIT_AS}, {"file size", unix.RLIMIT_FSIZE}, {"processor time", unix.RLIMIT_CPU}, {"core", unix.RLIMIT_CORE}} {
		var value unix.Rlimit
		report(limit.name+" read", unix.Getrlimit(limit.resource, &value))
		fmt.Printf("%s: %d\n", limit.name, value.Max)
	}
	env := os.Environ()
	slices.Sort(env)
	fmt.Printf("environment: %s\n", strings.Join(env, " "))
}

func TestIsolation(t *testing.T) {
	if missing := Missing(); missing != "" {
		// The image test runs on a system that must have all of the isolation.
		if os.Getenv("CMSY_TEST_IMAGE") != "" {
			t.Fatal(missing)
		}
		t.Skip(missing)
	}
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	listener, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	// A file that the server passed on, for example from its own parent.
	leak, err := os.Open(outside) //nolint:gosec // our file
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = leak.Close() }()
	inherited, err := unix.FcntlInt(leak.Fd(), unix.F_DUPFD, 100)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unix.Close(inherited) }()
	t.Setenv("CMSY_SECRET_KEY", "must not reach the program")

	env := []string{probeEnv + "=1", "OUTSIDE=" + outside, "ADDRESS=" + listener.Addr().String()}
	limits := Limits{Memory: 3 << 30, File: 1 << 20, CPU: 30}
	cmd := Command(context.Background(), Run{
		Path: program, Args: []string{noTests}, Dir: dir, Env: env, Limits: limits,
	})
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("probe: %v: %s", err, out)
	}
	got := map[string]string{}
	for line := range strings.Lines(string(out)) {
		name, value, _ := strings.Cut(strings.TrimSpace(line), ": ")
		got[name] = value
	}
	want := map[string]string{
		"write inside": "ok", "signal to itself": "ok", "inherited files": "[]",
		"memory": "3221225472", "file size": "1048576", "processor time": "30", "core": "0",
	}
	for _, name := range []string{
		"read outside", "read the environment of the server", "read /etc/passwd", "list outside", "write outside",
		"change outside", "link inside", "pipe inside",
	} {
		want[name] = "EACCES"
	}
	for _, name := range []string{
		"connect", "UDP socket", "unix socket", "signal to the server", "signal to all", "thread signal to the server",
		"ptrace", "process_vm_readv", "limits of the server", "pidfd_open", "new namespace", "new session",
		"new process", "io_uring", "keyring",
	} {
		want[name] = "EPERM"
	}
	for name, value := range want {
		result := got[name]
		// The dialer and the start of a process add text to the error.
		if result != value && (value != "EPERM" || !strings.HasSuffix(result, "operation not permitted")) {
			t.Errorf("%s: %q, want %q", name, result, value)
		}
	}
	if environment := got["environment"]; strings.Contains(environment, "CMSY_SECRET_KEY") {
		t.Errorf("environment: %s", environment)
	}
	data, err := os.ReadFile(outside) //nolint:gosec // our file
	if err != nil || string(data) != "secret" {
		t.Errorf("the file outside: %q, %v", data, err)
	}
}

// Without isolation the same attempts work, so the test above shows something.
func TestProbeWithoutIsolation(t *testing.T) {
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(context.Background(), program, noTests) //nolint:gosec // this test program
	cmd.Dir = t.TempDir()
	cmd.Env = []string{childEnv + "=1", probeEnv + "=1", "OUTSIDE=" + outside, "ADDRESS=127.0.0.1:1"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("probe: %v: %s", err, out)
	}
	for _, line := range []string{"read outside: ok", "change outside: ok", "signal to the server: ok", "UDP socket: ok"} {
		if !strings.Contains(string(out), line) {
			t.Errorf("no %q in\n%s", line, out)
		}
	}
}

func TestNoSecondStart(t *testing.T) {
	t.Setenv(childEnv, "1")
	cmd := Command(context.Background(), Run{
		Path: "/usr/bin/true", Dir: t.TempDir(),
		Limits: Limits{Memory: 3 << 30, File: 1 << 20, CPU: 30},
	})
	if err := cmd.Run(); err == nil {
		t.Error("a process of the isolation started a program")
	}
}

func TestSetupFailed(t *testing.T) {
	if Missing() != "" {
		t.Skip(Missing())
	}
	cmd := Command(context.Background(), Run{
		Path: "/usr/bin/no-such-program", Dir: t.TempDir(),
		Limits: Limits{Memory: 3 << 30, File: 1 << 20, CPU: 30},
	})
	out, err := cmd.CombinedOutput()
	if !SetupFailed(err) {
		t.Errorf("a missing program: %v: %s", err, out)
	}
}

func TestOpen(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(dir, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	opened, size, err := Open(file)
	if err != nil || size != 3 {
		t.Fatalf("a file: %d, %v", size, err)
	}
	_ = opened.Close()
	for _, name := range []string{"link", "pipe", ".", "missing"} {
		if opened, _, err := Open(filepath.Join(dir, name)); err == nil {
			t.Errorf("%s opens", name)
			_ = opened.Close()
		}
	}
}
