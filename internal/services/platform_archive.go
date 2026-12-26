package services

import (
	"archive/tar"
	"compress/gzip"
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func excludedSitePath(rel string) bool {
	top, _, _ := strings.Cut(rel, "/")
	return top == ".deploycp-backup" || top == ".deploycp-user-state" ||
		strings.HasPrefix(rel, ".deploycp/deploy/id_deploy")
}

func writeTarGz(srcRoot, destFile string, extraFiles ...map[string]string) error {
	srcRoot = filepath.Clean(srcRoot)
	source, err := os.OpenRoot(srcRoot)
	if err != nil {
		return err
	}
	defer source.Close()
	f, err := os.CreateTemp(filepath.Dir(destFile), ".deploycp-backup-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	err = filepath.WalkDir(srcRoot, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcRoot, path)
		if err != nil || rel == "." {
			return err
		}
		if excludedSitePath(rel) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		header.Name = filepath.ToSlash(rel)
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := source.Readlink(rel)
			if err != nil {
				return err
			}
			header.Linkname = target
		}
		if err := tw.WriteHeader(header); err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		in, err := source.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		defer in.Close()
		current, err := in.Stat()
		if err != nil || !os.SameFile(info, current) {
			return fmt.Errorf("backup source changed: %s", rel)
		}
		_, err = io.Copy(tw, in)
		return err
	})
	if err == nil && len(extraFiles) > 0 {
		for archiveName, diskPath := range extraFiles[0] {
			if archiveName == "" || filepath.IsAbs(archiveName) || strings.HasPrefix(filepath.Clean(archiveName), "..") {
				err = fmt.Errorf("unsafe backup metadata path: %s", archiveName)
				break
			}
			if err = addTarFile(tw, archiveName, diskPath); err != nil {
				break
			}
		}
	}
	if closeErr := tw.Close(); err == nil {
		err = closeErr
	}
	if closeErr := gz.Close(); err == nil {
		err = closeErr
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, destFile)
}

func addTarFile(tw *tar.Writer, archiveName, diskPath string) error {
	info, err := os.Stat(diskPath)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("backup metadata is not a regular file: %s", diskPath)
	}
	header, err := tar.FileInfoHeader(info, "")
	if err != nil {
		return err
	}
	header.Name = filepath.ToSlash(filepath.Clean(archiveName))
	header.Mode = 0o600
	if err := tw.WriteHeader(header); err != nil {
		return err
	}
	in, err := os.Open(diskPath)
	if err != nil {
		return err
	}
	defer in.Close()
	_, err = io.Copy(tw, in)
	return err
}

func extractBackupMetadata(archivePath, destRoot string) error {
	return unpackBackup(archivePath, destRoot, true)
}

func extractTarGzSafe(archivePath, destRoot string) error {
	return unpackBackup(archivePath, destRoot, false)
}

// Validate paths in both passes. Only copy database dumps to private staging.
// Root keeps filesystem operations inside the destination across path changes.
func unpackBackup(archivePath, destRoot string, metadata bool) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	if err := os.MkdirAll(destRoot, 0755); err != nil {
		return err
	}
	root, err := os.OpenRoot(destRoot)
	if err != nil {
		return err
	}
	defer root.Close()
	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			// tar EOF can occur before gzip verifies its trailer.
			_, err = io.Copy(io.Discard, gz)
			return err
		}
		if err != nil {
			return err
		}
		name := filepath.Clean(header.Name)
		if name == "." || !filepath.IsLocal(header.Name) || strings.Contains("/"+header.Name+"/", "/../") {
			return fmt.Errorf("backup contains unsafe path: %s", header.Name)
		}
		isMeta := name == ".deploycp-backup" || strings.HasPrefix(name, ".deploycp-backup/")
		if header.Typeflag == tar.TypeSymlink && (isMeta || header.Linkname == "" || filepath.IsAbs(header.Linkname) || !filepath.IsLocal(filepath.Join(filepath.Dir(name), header.Linkname))) {
			return fmt.Errorf("unsafe backup symlink: %s", name)
		}
		if metadata != isMeta {
			continue
		}
		mode := header.FileInfo().Mode().Perm()
		if metadata {
			mode = 0600
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(name, mode|0700); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := restoreMember(root, name, mode, tr); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if err := root.MkdirAll(filepath.Dir(name), 0755); err != nil {
				return err
			}
			if info, err := root.Lstat(name); err == nil && info.IsDir() {
				return fmt.Errorf("cannot replace a directory with a symlink: %s", name)
			}
			if err := root.Remove(name); err != nil && !os.IsNotExist(err) {
				return err
			}
			if err := root.Symlink(header.Linkname, name); err != nil {
				return err
			}
		}
	}
}

// Publish each restored file by rename. Truncating a pre-existing inode could
// modify another tenant's data through an existing symlink or hard link.
func restoreMember(root *os.Root, name string, mode os.FileMode, src io.Reader) error {
	parent := filepath.Dir(name)
	if err := root.MkdirAll(parent, 0755); err != nil {
		return err
	}
	dir, err := root.OpenRoot(parent)
	if err != nil {
		return err
	}
	defer dir.Close()
	base := filepath.Base(name)
	prev, err := dir.Lstat(base)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if prev != nil && !prev.Mode().IsRegular() {
		return fmt.Errorf("restore target is not a regular file: %s", name)
	}
	tmp := ".deploycp-restore-" + rand.Text()
	out, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer dir.Remove(tmp)
	defer out.Close()
	if _, err := io.Copy(out, src); err != nil {
		return err
	}
	if prev != nil && os.Geteuid() == 0 {
		if st, ok := prev.Sys().(*syscall.Stat_t); ok {
			if err := out.Chown(int(st.Uid), int(st.Gid)); err != nil {
				return err
			}
		}
	}
	if err := out.Chmod(mode.Perm()); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return dir.Rename(tmp, base)
}
