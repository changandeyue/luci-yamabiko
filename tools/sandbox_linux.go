// Test-only launcher. Never fall back to the router's own network, PID or mount namespace.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"syscall"
)

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func main() {
	if os.Getpid() != 1 {
		cmd := exec.Command("./sandbox")
		cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWPID | syscall.CLONE_NEWNET | syscall.CLONE_NEWNS, Pdeathsig: syscall.SIGKILL}
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		must(cmd.Run())
		return
	}
	runtime.LockOSThread()
	must(syscall.Mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, ""))
	must(syscall.Mount("proc", "box/proc", "proc", syscall.MS_NOSUID|syscall.MS_NODEV|syscall.MS_NOEXEC|syscall.MS_RDONLY, ""))
	for _, d := range []string{"null", "urandom", "zero"} {
		must(syscall.Mount("/dev/"+d, "box/dev/"+d, "", syscall.MS_BIND, ""))
	}
	if _, err := os.Stat("box/tmp/peer"); err == nil {
		must(syscall.Mount("/dev/net/tun", "box/dev/net/tun", "", syscall.MS_BIND, ""))
	}
	must(syscall.Chroot("box"))
	must(os.Chdir("/tmp"))
	must(syscall.Exec("/bin/sh", []string{"sh", "-eu", "test.sh"}, []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/tmp"}))
}
