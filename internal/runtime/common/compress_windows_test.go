//go:build windows

package common

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

var getCompressedFileSize = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCompressedFileSizeW")

// On Windows a rotated backup keeps its name and is compressed in place, so
// every program reads it as text, and it takes less room on disk.
func TestWindowsCompressesBackupsInPlace(t *testing.T) {
	path := filepath.Join(localTempDir(t), "service.log")
	var line strings.Builder
	for index := range 4096 {
		fmt.Fprintf(&line, "2026-12-19T06:50:%02d.000Z INFO request %d done\n", index%60, index)
	}
	content := line.String()
	log, err := OpenRotatingLog(path, int64(len(content)), 3)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err := log.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	backup := backupPath(path, 2)
	if archive := archivedBackup(path, 2); archive != "" {
		t.Fatalf("the backup was archived as %s", archive)
	}
	data, err := os.ReadFile(backup)
	if err != nil || string(data) != content {
		t.Fatalf("the backup does not read as it was written: %v", err)
	}
	name, _ := windows.UTF16PtrFromString(backup)
	var high uint32
	low, _, callErr := getCompressedFileSize.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&high)))
	if uint32(low) == 0xFFFFFFFF && callErr != windows.ERROR_SUCCESS {
		t.Fatal(callErr)
	}
	if onDisk := int64(high)<<32 | int64(uint32(low)); onDisk >= int64(len(content)) {
		t.Errorf("the backup takes %d bytes on disk for %d", onDisk, len(content))
	}
	// .1 stays as it is.
	if done, err := compressBackupInPlace(backupPath(path, 1)); !done || err != nil {
		t.Errorf("compressBackupInPlace(.1) = %v, %v", done, err)
	}
}
