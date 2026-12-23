// Package isolate runs a program that reads hostile files with only the rights
// that it needs. On Linux the program of the server starts itself again with a
// hidden command. That process limits itself with rlimits, Landlock and
// seccomp, and then it becomes the program. Other systems have no isolation.
package isolate

import (
	"context"
	"errors"
	"os"
	"os/exec"
)

// Limits of one process.
type Limits struct {
	// Memory is the largest address space in bytes.
	Memory uint64
	// File is the largest size of a written file in bytes.
	File uint64
	// CPU is the longest processor time in seconds.
	CPU uint64
}

// Run describes one run of a program.
type Run struct {
	// Path of the program.
	Path string
	Args []string
	// Dir is the working folder. It is the only folder where the program can
	// write.
	Dir string
	// Env is the whole environment. Nothing of the server goes into it.
	Env    []string
	Limits Limits
}

// setupExit is the exit code of the hidden command when it cannot start the
// program.
const setupExit = 125

// SetupFailed tells if the program did not run, because the isolation did not
// work. The error is then not about the file that the program reads.
func SetupFailed(err error) bool {
	exit, ok := errors.AsType[*exec.ExitError](err)
	return ok && exit.ExitCode() == setupExit
}

// childEnv marks a process that Command started. Such a process cannot start
// one more. The hidden command starts this program again, so without the mark a
// mistake there, for example in a test program, can start processes without an
// end.
const childEnv = "CMSY_ISOLATED"

// Command makes the command of a run. The end of ctx kills the process. Its
// standard input is empty.
func Command(ctx context.Context, run Run) *exec.Cmd {
	cmd := command(ctx, run)
	cmd.Dir = run.Dir
	// Only the mark and the variables of the run, not those of the server.
	cmd.Env = append([]string{childEnv + "=1"}, run.Env...)
	if os.Getenv(childEnv) != "" {
		cmd.Err = errors.New("a process of the isolation cannot start a program")
	}
	return cmd
}

// Open opens a file that the program wrote. A hostile file can control the
// program, so the result must be a normal file: a link or a pipe is not opened.
// It also gives the size.
func Open(path string) (*os.File, int64, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|noFollow, 0) //nolint:gosec // the caller gives the path
	if err != nil {
		return nil, 0, err
	}
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("not a normal file")
	}
	if err != nil {
		return nil, 0, errors.Join(err, file.Close())
	}
	return file, info.Size(), nil
}
