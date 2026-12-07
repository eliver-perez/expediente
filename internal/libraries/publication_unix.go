//go:build darwin || linux

package libraries

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func makePublicationDirectory(parent *os.Root) error {
	return parent.Mkdir(stagingDirectory, 0700)
}

func verifyPrivateDirectory(file *os.File) error {
	info, err := file.Stat()
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || stat.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0077 != 0 {
		return scanFailure("STORAGE_PATH_INVALID")
	}
	return verifyStagingACL(file)
}

func linkPublication(stage *os.Root, name string, dst *os.File, final string, _ string) error {
	dir, err := stage.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	return unix.Linkat(int(dir.Fd()), name, int(dst.Fd()), final, 0)
}
