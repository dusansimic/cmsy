package isolate

import "golang.org/x/sys/unix"

const (
	auditArch = unix.AUDIT_ARCH_X86_64
	// The x32 calls have the same CPU type and other numbers.
	firstForeign = 0x40000000
)

var refusedOfArch = []uint32{unix.SYS_FORK, unix.SYS_VFORK}
