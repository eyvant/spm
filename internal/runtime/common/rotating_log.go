package common

import (
	"archive/zip"
	"bufio"
	"compress/gzip"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultLogMaxBytes = int64(10 * 1024 * 1024)
	DefaultLogBackups  = 5
	// MaxLogBackups bounds --log-backups, and how far readers look for
	// rotated files.
	MaxLogBackups = 1000
)

// LogLimits returns the rotation size and backup count a service asked for,
// or the defaults for what it left unset.
func LogLimits(maxBytes int64, backups *int) (int64, int) {
	if maxBytes <= 0 {
		maxBytes = DefaultLogMaxBytes
	}
	count := DefaultLogBackups
	if backups != nil && *backups >= 0 {
		count = *backups
	}
	return maxBytes, count
}

// logBackupCount reports how many rotated files (.1, .2, ...) follow path.
// Readers do not need to know the service's --log-backups: rotation always
// keeps them numbered without gaps. A backup counts whether it is still
// plain or already archived (.N.gz, or .N.zip on Windows).
func logBackupCount(path string) int {
	count := 0
	for count < MaxLogBackups && backupExists(path, count+1) {
		count++
	}
	return count
}

// archiveSuffixes are the forms a compressed backup may take: gzip on Linux
// and macOS, zip on a Windows file system that cannot compress in place.
// Readers and rotation take each wherever they find it.
var archiveSuffixes = []string{".gz", ".zip"}

func backupPath(path string, index int) string { return fmt.Sprintf("%s.%d", path, index) }

// backupForms lists a backup's possible files: plain, then archived.
func backupForms(path string, index int) []string {
	plain := backupPath(path, index)
	forms := []string{plain}
	for _, suffix := range archiveSuffixes {
		forms = append(forms, plain+suffix)
	}
	return forms
}

// archivedBackup returns the archive of a backup, or "" when it has none.
func archivedBackup(path string, index int) string {
	for _, file := range backupForms(path, index)[1:] {
		if _, err := os.Stat(file); err == nil {
			return file
		}
	}
	return ""
}

func backupExists(path string, index int) bool {
	if _, err := os.Stat(backupPath(path, index)); err == nil {
		return true
	}
	return archivedBackup(path, index) != ""
}

type RotatingLog struct {
	mu      sync.Mutex
	path    string
	file    *os.File
	size    int64
	maximum int64
	backups int
	// compressing runs while older backups are compressed, after a rotation,
	// so that writing does not wait for it; the next rotation and Close do.
	compressing sync.WaitGroup
}

func OpenRotatingLog(path string, maximum int64, backups int) (*RotatingLog, error) {
	if maximum <= 0 || backups < 0 {
		return nil, fmt.Errorf("invalid log rotation limits")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	log := &RotatingLog{path: path, maximum: maximum, backups: backups}
	if info, err := os.Stat(path); err == nil && info.Size() >= maximum {
		if err := rotateLogFiles(path, backups); err != nil {
			return nil, err
		}
	} else if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if err := log.open(); err != nil {
		return nil, err
	}
	// Backups an earlier spm left plain, or whose compression was cut short,
	// are compressed now.
	log.compressBackups()
	return log, nil
}

// compressBackups compresses, in the background, every backup but the
// newest: .1 stays plain, so that spm logs --follow can still read the end
// of the file that was just rotated.
func (log *RotatingLog) compressBackups() {
	log.compressing.Add(1)
	go func() {
		defer log.compressing.Done()
		// A compression cut short by a kill leaves its temporary file; one
		// still being written, by another supervisor during a handoff, is
		// recent.
		for _, suffix := range archiveSuffixes {
			stale, err := filepath.Glob(log.path + ".*" + suffix + ".*.tmp")
			if err != nil {
				continue
			}
			for _, file := range stale {
				if info, err := os.Stat(file); err == nil && time.Since(info.ModTime()) > 10*time.Minute {
					_ = os.Remove(file)
				}
			}
		}
		for index := 2; index <= log.backups; index++ {
			// Best effort: a backup left plain is compressed at the next
			// rotation, and readers take it as it is.
			_ = compressBackup(log.path, index)
		}
	}()
}

// compressBackup compresses path.N: on Windows in place, under its own name
// (compress_windows.go), and where the file system cannot, as path.N.zip;
// on Linux and macOS as path.N.gz. The plain file is removed only once the
// archive is complete, so an interruption leaves one whole copy.
func compressBackup(path string, index int) error {
	plain := backupPath(path, index)
	if archivedBackup(path, index) != "" {
		// Archived before; the plain copy outlived an interruption.
		if err := os.Remove(plain); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if _, err := os.Stat(plain); os.IsNotExist(err) {
		return nil
	}
	if done, err := compressBackupInPlace(plain); done || os.IsNotExist(err) {
		return nil
	}
	return archiveBackup(path, index, backupArchiveSuffix)
}

// archiveBackup replaces path.N with path.N plus suffix, .gz or .zip.
func archiveBackup(path string, index int, suffix string) error {
	plain := backupPath(path, index)
	archive := plain + suffix
	source, err := os.Open(plain)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer source.Close()
	temporary := fmt.Sprintf("%s.%d.tmp", archive, os.Getpid())
	target, err := os.OpenFile(temporary, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	err = writeArchive(target, source, filepath.Base(plain), suffix)
	if closeErr := target.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(temporary, archive)
	}
	if err != nil {
		_ = os.Remove(temporary)
		return err
	}
	_ = source.Close()
	return os.Remove(plain)
}

// writeArchive compresses source into target: gzip, or a zip holding one
// file of that name, which Windows Explorer opens.
func writeArchive(target io.Writer, source *os.File, name, suffix string) error {
	if suffix == ".zip" {
		info, err := source.Stat()
		if err != nil {
			return err
		}
		header, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		header.Name, header.Method = name, zip.Deflate
		archive := zip.NewWriter(target)
		entry, err := archive.CreateHeader(header)
		if err == nil {
			_, err = io.Copy(entry, source)
		}
		if closeErr := archive.Close(); err == nil {
			err = closeErr
		}
		return err
	}
	writer := gzip.NewWriter(target)
	_, err := io.Copy(writer, source)
	if closeErr := writer.Close(); err == nil {
		err = closeErr
	}
	return err
}

func (log *RotatingLog) open() error {
	file, err := os.OpenFile(log.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return err
	}
	log.file, log.size = file, info.Size()
	return nil
}

func (log *RotatingLog) Write(data []byte) (int, error) {
	log.mu.Lock()
	defer log.mu.Unlock()
	written := 0
	for len(data) > 0 {
		if log.size >= log.maximum {
			if err := log.rotate(); err != nil {
				return written, err
			}
		}
		limit := int(log.maximum - log.size)
		if limit > len(data) {
			limit = len(data)
		}
		count, err := log.file.Write(data[:limit])
		written += count
		log.size += int64(count)
		data = data[count:]
		if err != nil {
			return written, err
		}
		if count == 0 {
			return written, os.ErrInvalid
		}
	}
	return written, nil
}

func (log *RotatingLog) rotate() error {
	if err := log.file.Close(); err != nil {
		return err
	}
	log.file = nil
	// The backups are renamed below: the last compression must be done.
	log.compressing.Wait()
	if err := rotateLogFiles(log.path, log.backups); err != nil {
		return err
	}
	if err := log.open(); err != nil {
		return err
	}
	log.compressBackups()
	return nil
}

// Close closes the log once the backups are compressed.
func (log *RotatingLog) Close() error {
	log.mu.Lock()
	defer log.mu.Unlock()
	defer log.compressing.Wait()
	if log.file == nil {
		return nil
	}
	err := log.file.Close()
	log.file = nil
	return err
}

func rotateLogFiles(path string, backups int) error {
	// Remove the oldest kept file, and any older ones left from a larger
	// --log-backups, plain or archived.
	for index := logBackupCount(path); index >= backups && index > 0; index-- {
		for _, file := range backupForms(path, index) {
			if err := os.Remove(file); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	if backups == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	for index := backups - 1; index >= 1; index-- {
		to := backupForms(path, index+1)
		for form, from := range backupForms(path, index) {
			if err := os.Rename(from, to[form]); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	if err := os.Rename(path, path+".1"); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// readBackup reads a backup, archived or plain; a missing one reads as
// os.ErrNotExist.
func readBackup(path string, index int) ([]byte, error) {
	archive := archivedBackup(path, index)
	if archive == "" {
		return os.ReadFile(backupPath(path, index))
	}
	if strings.HasSuffix(archive, ".zip") {
		reader, err := zip.OpenReader(archive)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", archive, err)
		}
		defer reader.Close()
		var data []byte
		for _, entry := range reader.File {
			part, err := readZipEntry(entry)
			if err != nil {
				return nil, fmt.Errorf("read %s: %w", archive, err)
			}
			data = append(data, part...)
		}
		return data, nil
	}
	file, err := os.Open(archive)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	reader, err := gzip.NewReader(file)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", archive, err)
	}
	defer reader.Close()
	return io.ReadAll(reader)
}

func readZipEntry(entry *zip.File) ([]byte, error) {
	reader, err := entry.Open()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	return io.ReadAll(reader)
}

// CompileLogGrep compiles a --grep pattern the way journalctl reads one, so
// spm logs filters alike on every platform: a regular expression that
// ignores case when the pattern has no uppercase letters. An empty pattern
// returns nil, which matches every line.
func CompileLogGrep(pattern string) (*regexp.Regexp, error) {
	if pattern == "" {
		return nil, nil
	}
	expression := pattern
	if strings.ToLower(pattern) == pattern {
		expression = "(?i)" + pattern
	}
	compiled, err := regexp.Compile(expression)
	if err != nil {
		return nil, fmt.Errorf("invalid --grep pattern %q: %w", pattern, err)
	}
	return compiled, nil
}

func PrintRotatedLogTail(w io.Writer, path string, count int, grep *regexp.Regexp) error {
	var data []byte
	for index := logBackupCount(path); index >= 0; index-- {
		var part []byte
		var err error
		if index > 0 {
			part, err = readBackup(path, index)
		} else {
			part, err = os.ReadFile(path)
		}
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		data = append(data, part...)
	}
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
		if line != "" && (grep == nil || grep.MatchString(line)) {
			lines = append(lines, line)
		}
	}
	if count >= 0 && len(lines) > count {
		lines = lines[len(lines)-count:]
	}
	for _, line := range lines {
		fmt.Fprintln(w, line)
	}
	return nil
}

func ReadRotatingLogUpdates(w io.Writer, path string, previous os.FileInfo, offset int64, grep *regexp.Regexp) (os.FileInfo, int64, error) {
	current, err := os.Stat(path)
	if os.IsNotExist(err) {
		return previous, offset, nil
	}
	if err != nil {
		return previous, offset, err
	}
	rotatedBackup := ""
	if previous != nil {
		for index := 1; index <= logBackupCount(path); index++ {
			backup := backupPath(path, index)
			info, statErr := os.Stat(backup)
			if statErr == nil && sameLogFile(previous, info) {
				rotatedBackup = backup
				break
			}
		}
	}
	if rotatedBackup != "" {
		if _, readErr := printLogFromOffset(w, rotatedBackup, offset, grep); readErr != nil {
			return previous, offset, readErr
		}
		offset = 0
	} else if previous != nil && !sameLogFile(previous, current) {
		offset = 0
	} else if current.Size() < offset {
		offset = 0
	}
	next, err := printLogFromOffset(w, path, offset, grep)
	return current, next, err
}

func sameLogFile(left, right os.FileInfo) bool {
	return os.SameFile(left, right) || left.Size() == right.Size() && left.ModTime().Equal(right.ModTime())
}

func printLogFromOffset(w io.Writer, path string, offset int64, grep *regexp.Regexp) (int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return offset, err
	}
	defer file.Close()
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return offset, err
	}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		if grep == nil || grep.MatchString(line) {
			fmt.Fprintln(w, line)
		}
	}
	if err := scanner.Err(); err != nil {
		return offset, err
	}
	return file.Seek(0, io.SeekCurrent)
}

// ParseLogSize parses a --log-max-size value: a number of bytes, optionally
// followed by K, M, G or T (powers of 1024), with or without a trailing B or
// iB.
func ParseLogSize(value string) (int64, error) {
	digits := 0
	for digits < len(value) && value[digits] >= '0' && value[digits] <= '9' {
		digits++
	}
	number, err := strconv.ParseInt(value[:digits], 10, 64)
	if digits == 0 || err != nil || number <= 0 {
		return 0, fmt.Errorf("invalid log size %q", value)
	}
	suffix := strings.TrimSuffix(strings.TrimSuffix(strings.ToUpper(value[digits:]), "B"), "I")
	shift := 0
	if suffix != "" {
		index := strings.Index("KMGT", suffix)
		if len(suffix) != 1 || index < 0 {
			return 0, fmt.Errorf("invalid log size %q", value)
		}
		shift = (index + 1) * 10
	}
	if number > math.MaxInt64>>shift {
		return 0, fmt.Errorf("invalid log size %q", value)
	}
	return number << shift, nil
}
