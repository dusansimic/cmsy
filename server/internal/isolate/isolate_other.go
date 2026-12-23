//go:build !linux

package isolate

import (
	"context"
	"os/exec"
)

// Without isolation nothing stops the program from writing links, and there is
// no portable way to refuse them.
const noFollow = 0

// Missing tells which part of the isolation this system does not have. It is
// empty if all of it works.
func Missing() string { return "the isolation of programs works only on Linux" }

func command(ctx context.Context, run Run) *exec.Cmd {
	return exec.CommandContext(ctx, run.Path, run.Args...) //nolint:gosec // the caller gives the program
}
