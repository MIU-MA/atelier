package winfs

import (
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strings"
)

func protectedDirectories() []string {
	var dirs []string
	for _, id := range []*windows.KNOWNFOLDERID{
		windows.FOLDERID_Desktop, windows.FOLDERID_PublicDesktop, windows.FOLDERID_Startup,
		windows.FOLDERID_CommonStartup, windows.FOLDERID_Windows, windows.FOLDERID_ProgramFiles,
		windows.FOLDERID_ProgramFilesX86,
	} {
		if dir, err := windows.KnownFolderPath(id, 0); err == nil {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

func realPath(path string) (string, error) {
	absolute, err := filepath.EvalSymlinks(path)
	if err == nil || !errors.Is(err, os.ErrPermission) {
		return absolute, err
	}
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	f, err := windows.CreateFile(ptr, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(f)
	buf := make([]uint16, 32768)
	n, err := windows.GetFinalPathNameByHandle(f, &buf[0], uint32(len(buf)), 0)
	if err != nil {
		return "", err
	}
	if n == 0 || int(n) >= len(buf) {
		return "", ErrPath
	}
	value := windows.UTF16ToString(buf[:n])
	if !strings.HasPrefix(value, "\\\\?\\") || strings.HasPrefix(value, "\\\\?\\UNC\\") {
		return "", ErrPath
	}
	return strings.TrimPrefix(value, "\\\\?\\"), nil
}
