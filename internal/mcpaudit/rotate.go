package mcpaudit

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const defaultAuditFileName = "mcp-audit.jsonl"

// ResolvePath resolves a configured path or directory into the target JSONL file path and lock file path.
// An empty path disables MCP audit logging.
func ResolvePath(raw string) (filePath, lockPath string, enabled bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", false
	}

	isDir := strings.HasSuffix(trimmed, "/") || strings.HasSuffix(trimmed, string(filepath.Separator))
	if !isDir {
		if info, err := os.Stat(trimmed); err == nil && info.IsDir() {
			isDir = true
		}
	}

	cleaned := filepath.Clean(trimmed)
	if isDir {
		filePath = filepath.Join(cleaned, defaultAuditFileName)
	} else {
		filePath = cleaned
	}
	return filePath, filePath + ".lock", true
}

func writeBatchLocked(filePath, lockPath string, lines [][]byte, maxBytes int64, maxBackups int) (rotations int64, err error) {
	if len(lines) == 0 {
		return 0, nil
	}
	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return 0, err
	}

	// O_CREATE permissions only apply to new files. Never reuse a
	// redirected path or append private responses to a shared file.
	if _, err := privateFileSize(lockPath); err != nil {
		return 0, err
	}
	lockFile, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return 0, err
	}
	defer func() {
		_ = unlockFile(lockFile)
		_ = lockFile.Close()
	}()

	if err := lockFileExclusive(lockFile); err != nil {
		return 0, err
	}

	var f *os.File
	defer func() {
		if f != nil {
			_ = f.Close()
		}
	}()

	currentSize, err := privateFileSize(filePath)
	if err != nil {
		return 0, err
	}

	for _, line := range lines {
		if maxBytes > 0 && currentSize > 0 && currentSize+int64(len(line)) > maxBytes {
			if f != nil {
				if closeErr := f.Close(); closeErr != nil {
					f = nil
					return rotations, closeErr
				}
				f = nil
			}
			if rotErr := rotateLocked(filePath, maxBackups); rotErr != nil {
				return rotations, rotErr
			}
			rotations++
			currentSize = 0
		}

		if f == nil {
			f, err = os.OpenFile(filePath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
			if err != nil {
				return rotations, err
			}
			if info, statErr := f.Stat(); statErr == nil {
				currentSize = info.Size()
			}
		}

		n, writeErr := f.Write(line)
		currentSize += int64(n)
		if writeErr != nil {
			return rotations, writeErr
		}
		if n != len(line) {
			return rotations, os.ErrInvalid
		}
	}

	if f != nil {
		if closeErr := f.Close(); closeErr != nil {
			f = nil
			return rotations, closeErr
		}
		f = nil
	}
	return rotations, nil
}

func privateFileSize(path string) (int64, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return 0, os.ErrPermission
	}
	return info.Size(), nil
}

func rotateLocked(filePath string, maxBackups int) error {
	if maxBackups < 0 {
		maxBackups = 0
	}
	pruneExcessBackups(filePath, maxBackups)

	if maxBackups == 0 {
		if err := os.Remove(filePath); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}

	for i := maxBackups - 1; i >= 1; i-- {
		src := fmt.Sprintf("%s.%d", filePath, i)
		dst := fmt.Sprintf("%s.%d", filePath, i+1)
		if _, err := os.Stat(src); err == nil {
			if err := os.Rename(src, dst); err != nil {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		}
	}

	if _, err := os.Stat(filePath); err == nil {
		if err := os.Rename(filePath, filePath+".1"); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	return nil
}

func pruneExcessBackups(filePath string, maxBackups int) {
	dir := filepath.Dir(filePath)
	base := filepath.Base(filePath)
	prefix := base + "."

	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		suffix := strings.TrimPrefix(name, prefix)
		// Never touch .lock or non-numeric suffixes.
		n, err := strconv.Atoi(suffix)
		if err != nil || n <= 0 || strconv.Itoa(n) != suffix {
			continue
		}
		// Keep slots 1..maxBackups-1 before renaming; >= maxBackups will be overwritten or removed.
		if maxBackups == 0 || n >= maxBackups {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}
