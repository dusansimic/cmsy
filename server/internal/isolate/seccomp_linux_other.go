//go:build linux && !amd64 && !arm64

package isolate

import "golang.org/x/sys/unix"

// cmsy has no filter for this CPU type. The server warns at its start.
const auditArch = 0

func seccompFilter(int) []unix.SockFilter { return []unix.SockFilter{{}} }
