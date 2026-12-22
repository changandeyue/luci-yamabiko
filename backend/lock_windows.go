package main

import "errors"

// Host unit tests exercise the portable logic; service actions are Linux-only.
func downloadLock() (func(), error) { return lock() }
func probeLock() (func(), error)    { return lock() }
func lock() (func(), error)         { return nil, errors.New("Linux required") }
