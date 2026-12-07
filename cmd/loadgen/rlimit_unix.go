//go:build unix

package main

import "syscall"

// raiseFileLimit lifts the soft open-files limit towards the hard limit, since
// every connection is a file descriptor. Returns the resulting soft limit.
func raiseFileLimit() uint64 {
	var lim syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &lim); err != nil {
		return 0
	}
	want := lim.Max
	if want > 1<<20 {
		want = 1 << 20
	}
	if lim.Cur < want {
		next := lim
		next.Cur = want
		if syscall.Setrlimit(syscall.RLIMIT_NOFILE, &next) != nil {
			next.Cur = 10240 // macOS often caps below the reported hard limit
			if next.Cur > lim.Cur && syscall.Setrlimit(syscall.RLIMIT_NOFILE, &next) == nil {
				return uint64(next.Cur)
			}
			return uint64(lim.Cur)
		}
		return uint64(want)
	}
	return uint64(lim.Cur)
}
