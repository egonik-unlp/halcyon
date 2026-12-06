//go:build unix

package push

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// lock takes .halcyon/push.lock, so the Stop hook, the web server and a batch never push at once.
func lock(root string, wait bool) (func(), error) {
	if err := os.MkdirAll(filepath.Join(root, ".halcyon"), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(root, ".halcyon", "push.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	how := syscall.LOCK_EX
	if !wait {
		how |= syscall.LOCK_NB
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrBusy
		}
		return nil, err
	}
	return func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}
