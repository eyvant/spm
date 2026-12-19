//go:build windows

package common

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows keeps a rotated backup under its own name and compresses it with
// NTFS's Windows Overlay Filter (WOF), as `compact /c /exe:lzx` does: every
// program still reads it as the plain text it is, and LZX makes it about as
// small as gzip would. A backup is only renamed and deleted after it rotates,
// which keeps it compressed; a write would undo it.

// backupArchiveSuffix is what a Windows backup becomes where the file
// system cannot compress it in place: a zip, which Explorer opens.
const backupArchiveSuffix = ".zip"

const (
	fsctlSetExternalBacking = 0x9030C
	fsctlGetExternalBacking = 0x90310
	wofCurrentVersion       = 1
	wofProviderFile         = 2
	fileProviderVersion     = 1
	fileProviderLZX         = 1

	errorObjectNotExternallyBacked = windows.Errno(342)
	errorCompressionNotBeneficial  = windows.Errno(344)
)

type wofFileInfo struct {
	wofVersion, wofProvider   uint32
	version, algorithm, flags uint32
}

// compressBackupInPlace compresses a backup in place with WOF LZX. It
// reports false where the file system cannot, such as ReFS, FAT or a network
// share, and the backup is then archived as a zip instead.
func compressBackupInPlace(path string) (bool, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false, err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(handle)
	var returned uint32
	var current [64]byte
	err = windows.DeviceIoControl(handle, fsctlGetExternalBacking, nil, 0, &current[0], uint32(len(current)), &returned, nil)
	if err == nil {
		// Compressed already.
		return true, nil
	}
	if !errors.Is(err, errorObjectNotExternallyBacked) {
		return false, nil
	}
	info := wofFileInfo{wofVersion: wofCurrentVersion, wofProvider: wofProviderFile, version: fileProviderVersion, algorithm: fileProviderLZX}
	err = windows.DeviceIoControl(handle, fsctlSetExternalBacking, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), nil, 0, &returned, nil)
	if err == nil || errors.Is(err, errorCompressionNotBeneficial) {
		// A backup too small to gain stays as it is, with no zip either.
		return true, nil
	}
	return false, nil
}
