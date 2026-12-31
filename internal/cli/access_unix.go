//go:build !windows

package cli

import "os"

func privateAccess(_ string, info os.FileInfo) bool {
	return info.Mode().Perm()&0077 == 0
}
