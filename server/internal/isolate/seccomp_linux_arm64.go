package isolate

import "golang.org/x/sys/unix"

const (
	auditArch    = unix.AUDIT_ARCH_AARCH64
	firstForeign = 0
)

// arm64 has no fork and vfork, only clone.
var refusedOfArch []uint32
