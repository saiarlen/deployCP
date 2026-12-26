package utils

import (
	"bytes"
	"fmt"
	"os"
	"syscall"
)

const maxLogBytes = 2 << 20

// TailLog preserves Split/Join semantics (including a final empty line), but
// scans backward and limits the response even for a single oversized entry.
func TailLog(path string, lines int) (string, error) {
	if lines <= 0 {
		return "", nil
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("log is not a regular file")
	}
	size := info.Size()
	if size == 0 {
		return "", nil
	}
	start := size
	block := make([]byte, min(int64(16384), size))
	for start > 0 && size-start < maxLogBytes {
		count := min(int64(len(block)), start)
		start -= count
		buf := block[:count]
		if _, err := f.ReadAt(buf, start); err != nil {
			return "", err
		}
		for lines > 0 {
			pos := bytes.LastIndexByte(buf, '\n')
			if pos < 0 {
				break
			}
			lines--
			if lines == 0 {
				if start+count == size {
					return string(block[pos+1 : count]), nil
				}
				start += int64(pos) + 1
				break
			}
			buf = buf[:pos]
		}
		if lines == 0 {
			break
		}
	}
	data := make([]byte, size-start)
	if _, err := f.ReadAt(data, start); err != nil {
		return "", err
	}
	if lines > 0 && start > 0 {
		return "[Earlier log data omitted]\n" + string(data), nil
	}
	return string(data), nil
}
