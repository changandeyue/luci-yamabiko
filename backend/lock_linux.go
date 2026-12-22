package main

import (
	"os"
	"syscall"
)

func lock() (func(), error) {
	return fileLock("/var/lock/tsubasa.rpc", os.O_CREATE|os.O_RDWR)
}

func downloadLock() (func(), error) {
	return fileLock("/var/lock/tsubasa.download", os.O_CREATE|os.O_RDWR)
}
func probeLock() (func(), error) {
	return fileLock(runtimeDir+"/revision", os.O_RDONLY)
}

func fileLock(path string, flags int) (func(), error) {
	f, err := os.OpenFile(path, flags, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}
