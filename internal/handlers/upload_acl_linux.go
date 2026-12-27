package handlers

import (
	"golang.org/x/sys/unix"
	"os"
)

// Rename does not inherit the destination's default ACL. Copy only the
// access ACL, never capabilities or other security attributes.
func copyUploadACL(source, part *os.File) error {
	const key = "system.posix_acl_access"
	acl := make([]byte, 65536)
	n, err := unix.Fgetxattr(int(source.Fd()), key, acl)
	if err == unix.ENOTSUP {
		return nil
	}
	if err == unix.ENODATA {
		err = unix.Fremovexattr(int(part.Fd()), key)
		if err == unix.ENODATA || err == unix.ENOTSUP {
			return nil
		}
		return err
	}
	if err != nil {
		return err
	}
	return unix.Fsetxattr(int(part.Fd()), key, acl[:n], 0)
}
