package update

import (
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

// Exchange swaps two folders in one step, so the path of the app always holds
// a whole app, the old one or the new one, even if the power fails.
func Exchange(a, b string) error {
	err := unix.RenamexNp(a, b, unix.RENAME_SWAP)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, unix.EPERM), errors.Is(err, unix.EACCES):
		return fmt.Errorf("macOS did not allow the bridge to replace itself (System Settings, Privacy & Security, App Management may need to allow Apple Music Bridge): %w", err)
	case errors.Is(err, unix.ENOTSUP), errors.Is(err, unix.EINVAL):
		return fmt.Errorf("this disk cannot swap folders in one step, so nothing was changed: %w", err)
	}
	return fmt.Errorf("the folders could not be swapped: %w", err)
}
