//go:build !windows

package common

// backupArchiveSuffix is how Linux and macOS compress backups: gzip, which
// zcat and zless read.
const backupArchiveSuffix = ".gz"

// compressBackupInPlace reports false: Linux and macOS archive backups.
func compressBackupInPlace(string) (bool, error) { return false, nil }
