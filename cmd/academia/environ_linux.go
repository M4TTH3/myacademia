package main

import "syscall"

// hideEnviron makes /proc/<pid>/environ, which keeps the password,
// readable only by root.
func hideEnviron() {
	syscall.RawSyscall(syscall.SYS_PRCTL, syscall.PR_SET_DUMPABLE, 0, 0)
}
