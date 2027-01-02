package handlers

import (
	"crypto/rand"
	"crypto/sha256"
	"deploycp/internal/feedback"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v2"
)

// Leave room for multipart headers under the panel proxy’s 1 MiB default.
const uploadPart = 768 << 10
const maxUpload = 128 << 20

var uploadToken = regexp.MustCompile("^[a-f0-9]{32}$")
var stagedName = regexp.MustCompile("^part-[a-f0-9]{64}$")

// Take the mode and ACL from the existing target, or from an empty
// sibling created with the ordinary uploader's permissions. This lets the
// filesystem apply the site's umask and inherited collaboration ACLs.
func uploadPermissions(base *os.Root, rel string, part *os.File) error {
	info, err := base.Lstat(rel)
	var source *os.File
	if os.IsNotExist(err) {
		name := filepath.Join(filepath.Dir(rel), ".deploycp-mode-"+rand.Text())
		source, err = base.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0664)
		if err != nil {
			return err
		}
		if err = base.Remove(name); err != nil {
			source.Close()
			return err
		}
	} else {
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 {
			return fmt.Errorf("expected a regular file without additional links")
		}
		source, err = base.OpenFile(rel, os.O_WRONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
	}
	defer source.Close()
	st, err := source.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || info != nil && !os.SameFile(info, st) {
		return fmt.Errorf("upload target changed")
	}
	if err = copyUploadACL(source, part); err != nil {
		return err
	}
	return part.Chmod(st.Mode().Perm())
}

func checkUploadTarget(dest string, overwrite bool) error {
	info, err := os.Lstat(dest)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return fmt.Errorf("invalid upload target")
	}
	if !overwrite {
		return os.ErrExist
	}
	return nil
}

func uploadConflict(c *fiber.Ctx) error {
	response := publicError(c, feedback.Failure("ALREADY_EXISTS", "A file with this name already exists.", ""))
	response["conflict"] = true
	return c.JSON(response)
}

// Stage outside htdocs and expose only complete uploads. Check early to
// avoid transferring a large file twice, then enforce the choice at publish.
func appendUpload(root, dest, id string, offset, total int64, src io.Reader, overwrite bool) error {
	invalid := fmt.Errorf("invalid or interrupted upload")
	if !uploadToken.MatchString(id) || total < 0 || total > maxUpload || offset < 0 || (offset != 0 && offset >= total) || offset%uploadPart != 0 || ensureCreatablePathWithinRoot(root, dest) != nil {
		return invalid
	}
	if offset == 0 {
		if err := checkUploadTarget(dest, overwrite); err != nil {
			return err
		}
	}
	rel, err := filepath.Rel(root, dest)
	if err != nil || !filepath.IsLocal(rel) || rel == "." {
		return invalid
	}
	base, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer base.Close()
	const stage = ".deploycp-uploads"
	if err = base.Mkdir(stage, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	if st, err := base.Lstat(stage); err != nil || !st.IsDir() || st.Mode().Perm() != 0700 {
		return invalid
	}
	dir, err := base.OpenRoot(stage)
	if err != nil {
		return err
	}
	defer dir.Close()
	name := fmt.Sprintf("part-%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%t:%s", id, total, overwrite, rel))))
	flags := os.O_WRONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	if offset == 0 {
		flags |= os.O_CREATE | os.O_EXCL
		if d, e := dir.Open("."); e == nil {
			names, _ := d.Readdirnames(512)
			d.Close()
			for _, n := range names {
				if stagedName.MatchString(n) {
					if st, e := dir.Lstat(n); e == nil && st.Mode().IsRegular() && time.Since(st.ModTime()) > 24*time.Hour {
						_ = dir.Remove(n)
					}
				}
			}
		}
	}
	f, err := dir.OpenFile(name, flags, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return invalid
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Sys().(*syscall.Stat_t).Nlink != 1 || st.Size() != offset {
		return invalid
	}
	size := min(int64(uploadPart), total-offset)
	if _, err = f.Seek(offset, 0); err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(src, size+1))
	if err != nil || n != size {
		_ = dir.Remove(name)
		return invalid
	}
	if n+offset == total {
		current, e := dir.Lstat(name)
		if e != nil || !os.SameFile(st, current) || uploadPermissions(base, rel, f) != nil || f.Sync() != nil {
			_ = dir.Remove(name)
			return invalid
		}
		if !overwrite {
			// Link fails atomically if another upload created the name meanwhile.
			err = base.Link(stage+"/"+name, rel)
			_ = dir.Remove(name)
			if os.IsExist(err) {
				return os.ErrExist
			}
			return err
		}
		if err := base.Rename(stage+"/"+name, rel); err != nil {
			_ = dir.Remove(name)
			return invalid
		}
	}
	return nil
}

// Older clients submit a complete multipart file. Give those requests
// the same atomic publication and metadata rules as chunked uploads.
func uploadWhole(root, dest string, size int64, src io.Reader, overwrite bool) error {
	var token [16]byte
	rand.Read(token[:])
	id := fmt.Sprintf("%x", token)
	if size < 0 || size > maxUpload {
		return fmt.Errorf("invalid upload size")
	}
	for offset := int64(0); ; offset += uploadPart {
		length := min(int64(uploadPart), size-offset)
		if err := appendUpload(root, dest, id, offset, size, io.LimitReader(src, length), overwrite); err != nil {
			return err
		}
		if offset+length == size {
			return nil
		}
	}
}

func (h *ElfinderHandler) uploadChunk(c *fiber.Ctx, root string) error {
	fail := func() error { return fileError(c, "Upload failed. Retry the file (128 MiB maximum).") }
	if root != "/site" || h.base != nil || c.Method() != fiber.MethodPost {
		return fail()
	}
	dir, e := h.resolveTarget(root, c.FormValue("target"))
	offset, e1 := strconv.ParseInt(c.FormValue("offset"), 10, 64)
	total, e2 := strconv.ParseInt(c.FormValue("total"), 10, 64)
	file, e3 := c.FormFile("upload[]")
	if e != nil || e1 != nil || e2 != nil || e3 != nil || file.Filename != filepath.Base(file.Filename) || file.Filename == "." || file.Filename == ".." || file.Size > uploadPart {
		return fail()
	}
	dest := filepath.Join(dir, file.Filename)
	src, e := file.Open()
	if e != nil {
		return fail()
	}
	defer src.Close()
	err := appendUpload(root, dest, c.FormValue("upload_id"), offset, total, src, c.FormValue("overwrite") == "1")
	if err == os.ErrExist {
		return uploadConflict(c)
	}
	if err != nil {
		return fail()
	}
	if offset+file.Size < total {
		return c.JSON(fiber.Map{"next": offset + file.Size})
	}
	st, e := os.Stat(dest)
	if e != nil {
		return fail()
	}
	return c.JSON(fiber.Map{"added": []elfEntry{buildElfEntry(root, dest, st)}})
}
