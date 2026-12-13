//go:build !linux

package main

import "errors"

func reserveSpace(dir, id string, size int64) error {
	return errors.New("physical reservations require the Linux storage gateway")
}
