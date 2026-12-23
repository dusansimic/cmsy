//go:build linux && (amd64 || arm64)

package isolate

import "golang.org/x/sys/unix"

// The system calls that a decoder of pictures never needs. They fail with EPERM.
var refused = append([]uint32{
	// The network and other processes through sockets.
	unix.SYS_SOCKET,
	// Other processes.
	unix.SYS_PTRACE, unix.SYS_PROCESS_VM_READV, unix.SYS_PROCESS_VM_WRITEV, unix.SYS_KCMP,
	unix.SYS_TKILL, unix.SYS_RT_SIGQUEUEINFO, unix.SYS_RT_TGSIGQUEUEINFO,
	unix.SYS_PIDFD_OPEN, unix.SYS_PIDFD_GETFD, unix.SYS_PIDFD_SEND_SIGNAL,
	// New processes and groups, so that nothing lives longer than the program.
	unix.SYS_SETSID, unix.SYS_SETPGID,
	// Parts of the kernel with many errors in the past.
	unix.SYS_IO_URING_SETUP, unix.SYS_IO_URING_ENTER, unix.SYS_IO_URING_REGISTER,
	unix.SYS_BPF, unix.SYS_PERF_EVENT_OPEN, unix.SYS_USERFAULTFD,
	// Namespaces and mounts.
	unix.SYS_UNSHARE, unix.SYS_SETNS, unix.SYS_MOUNT, unix.SYS_UMOUNT2, unix.SYS_PIVOT_ROOT,
	unix.SYS_CHROOT, unix.SYS_OPEN_TREE, unix.SYS_MOVE_MOUNT, unix.SYS_FSOPEN, unix.SYS_FSCONFIG,
	unix.SYS_FSMOUNT, unix.SYS_FSPICK, unix.SYS_MOUNT_SETATTR, unix.SYS_OPEN_BY_HANDLE_AT,
	// Keyrings.
	unix.SYS_ADD_KEY, unix.SYS_REQUEST_KEY, unix.SYS_KEYCTL,
}, refusedOfArch...)

// The offsets in struct seccomp_data. Both CPU types are little-endian, so the
// low half of an argument is first.
const (
	offsetNumber = 0
	offsetArch   = 4
	offsetArg0   = 16
)

const namespaceFlags = unix.CLONE_NEWNS | unix.CLONE_NEWCGROUP | unix.CLONE_NEWUTS | unix.CLONE_NEWIPC |
	unix.CLONE_NEWUSER | unix.CLONE_NEWPID | unix.CLONE_NEWNET

// seccompFilter is the filter for the process with the ID pid.
func seccompFilter(pid int) []unix.SockFilter {
	load := func(offset uint32) unix.SockFilter {
		return unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: offset}
	}
	// jump goes over the next yes or no instructions.
	jump := func(test uint16, k uint32, yes, no uint8) unix.SockFilter {
		return unix.SockFilter{Code: unix.BPF_JMP | test | unix.BPF_K, K: k, Jt: yes, Jf: no}
	}
	result := func(k uint32) unix.SockFilter {
		return unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: k}
	}
	allowed := result(unix.SECCOMP_RET_ALLOW)
	denied := result(unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM))

	out := []unix.SockFilter{
		// Another CPU type has other numbers, for example a 32-bit call.
		load(offsetArch),
		jump(unix.BPF_JEQ, auditArch, 1, 0),
		result(unix.SECCOMP_RET_KILL_PROCESS),
		load(offsetNumber),
	}
	if firstForeign != 0 {
		out = append(out, jump(unix.BPF_JGE, firstForeign, 0, 1), denied)
	}
	for _, number := range refused {
		out = append(out, jump(unix.BPF_JEQ, number, 0, 1), denied)
	}
	// The library of C then uses clone, whose flags the filter can read.
	out = append(out, jump(unix.BPF_JEQ, unix.SYS_CLONE3, 0, 1),
		result(unix.SECCOMP_RET_ERRNO|uint32(unix.ENOSYS)))
	// Only new threads.
	out = append(out,
		jump(unix.BPF_JEQ, unix.SYS_CLONE, 0, 5),
		load(offsetArg0),
		jump(unix.BPF_JSET, namespaceFlags, 2, 0),
		jump(unix.BPF_JSET, unix.CLONE_THREAD, 0, 1),
		allowed,
		denied,
	)
	// Signals and limits only for the process itself.
	self := uint32(pid) //nolint:gosec // a process ID
	for _, number := range []uint32{unix.SYS_KILL, unix.SYS_TGKILL} {
		out = append(out,
			jump(unix.BPF_JEQ, number, 0, 4),
			load(offsetArg0),
			jump(unix.BPF_JEQ, self, 0, 1),
			allowed,
			denied,
		)
	}
	return append(out,
		jump(unix.BPF_JEQ, unix.SYS_PRLIMIT64, 0, 5),
		load(offsetArg0),
		// 0 means the process itself.
		jump(unix.BPF_JEQ, 0, 1, 0),
		jump(unix.BPF_JEQ, self, 0, 1),
		allowed,
		denied,
		allowed,
	)
}
