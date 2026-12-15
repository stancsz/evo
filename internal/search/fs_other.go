//go:build !windows

package search

import (
	"io/fs"
	"os"
)

func hiddenInfo(fs.FileInfo) bool { return false }

func isLinkOrReparse(info fs.FileInfo) bool {
	return info.Mode()&os.ModeSymlink != 0
}
