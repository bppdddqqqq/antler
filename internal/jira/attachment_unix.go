//go:build unix

package jira

import (
	"fmt"
	"os"
	"syscall"
)

// checkOwnerAndMode refuses a download folder another account owns, or one
// this account owns that its group or anyone else may write into: either way
// someone else can plant a name in it for the download to land on.
func checkOwnerAndMode(dir string, fi os.FileInfo, uid int, via string) error {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && uid >= 0 && int64(st.Uid) != int64(uid) {
		return fmt.Errorf("%s is owned by uid %d, not by you (uid %d), so antler will not download into it: "+
			"another account could read or replace what lands there. Have it removed, or set %s to a folder "+
			"of your own, and run the command again", dir, st.Uid, uid, via)
	}
	if perm := fi.Mode().Perm(); perm&0o022 != 0 {
		return fmt.Errorf("%s is writable by others (mode %04o), so antler will not download into it: "+
			"another account could plant a file there for a download to be written through. "+
			"Remove it, or run chmod 700 on it, and run the command again", dir, perm)
	}
	return nil
}
