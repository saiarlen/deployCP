package handlers

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"

	"deploycp/internal/config"
	"deploycp/internal/middleware"
	"deploycp/internal/models"
	"deploycp/internal/platform"
	"deploycp/internal/services"
	"deploycp/internal/system"
)

type ElfinderHandler struct {
	base           *BaseHandler
	websiteService *services.WebsiteService
	platform       platform.Adapter
	runner         *system.Runner
}

func NewElfinderHandler(cfg *config.Config, sessions *middleware.SessionManager, ws *services.WebsiteService, platformAdapter platform.Adapter, runner *system.Runner) *ElfinderHandler {
	return &ElfinderHandler{
		base:           &BaseHandler{Config: cfg, Sessions: sessions},
		websiteService: ws,
		platform:       platformAdapter,
		runner:         runner,
	}
}

const volID = "l1_"

func elfHash(rel string) string {
	if rel == "" || rel == "." {
		rel = "/"
	} else if rel[0] != '/' {
		rel = "/" + rel
	}
	return volID + base64.URLEncoding.WithPadding(base64.NoPadding).EncodeToString([]byte(rel))
}

func elfUnhash(hash string) (string, error) {
	if !strings.HasPrefix(hash, volID) {
		return "", fmt.Errorf("invalid hash")
	}
	b, err := base64.URLEncoding.WithPadding(base64.NoPadding).DecodeString(hash[len(volID):])
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func elfSafe(root, rel string) (string, error) {
	if rel == "" || rel == "/" {
		return root, nil
	}
	joined := filepath.Join(root, filepath.Clean(rel))
	abs, err := filepath.Abs(joined)
	if err != nil {
		return "", fmt.Errorf("invalid path")
	}
	if !pathWithinRoot(root, abs) {
		return "", fmt.Errorf("path escapes root")
	}
	if err := ensureExistingPathWithinRoot(root, abs); err != nil {
		return "", err
	}
	return abs, nil
}

func pathWithinRoot(root, candidate string) bool {
	cleanRoot := filepath.Clean(root)
	cleanCandidate := filepath.Clean(candidate)
	rel, err := filepath.Rel(cleanRoot, cleanCandidate)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func realPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("invalid path")
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	return filepath.Clean(real), nil
}

func ensureExistingPathWithinRoot(root, candidate string) error {
	realRoot, err := realPath(root)
	if err != nil {
		return err
	}
	realCandidate, err := realPath(candidate)
	if err != nil {
		return err
	}
	if !pathWithinRoot(realRoot, realCandidate) {
		return fmt.Errorf("path escapes root")
	}
	return nil
}

func ensureCreatablePathWithinRoot(root, candidate string) error {
	abs, err := filepath.Abs(candidate)
	if err != nil {
		return fmt.Errorf("invalid path")
	}
	if !pathWithinRoot(root, abs) {
		return fmt.Errorf("path escapes root")
	}
	if _, err := os.Lstat(abs); err == nil {
		return ensureExistingPathWithinRoot(root, abs)
	}
	realRoot, err := realPath(root)
	if err != nil {
		return err
	}
	parent := filepath.Dir(abs)
	for {
		if _, err := os.Lstat(parent); err == nil {
			break
		}
		next := filepath.Dir(parent)
		if next == parent || !pathWithinRoot(root, next) {
			return fmt.Errorf("path escapes root")
		}
		parent = next
	}
	realParent, err := realPath(parent)
	if err != nil {
		return err
	}
	if !pathWithinRoot(realRoot, realParent) {
		return fmt.Errorf("path escapes root")
	}
	return nil
}

type elfEntry struct {
	Name   string `json:"name"`
	Hash   string `json:"hash"`
	PHash  string `json:"phash,omitempty"`
	Mime   string `json:"mime"`
	Ts     int64  `json:"ts"`
	Size   int64  `json:"size"`
	Dirs   int    `json:"dirs,omitempty"`
	Read   int    `json:"read"`
	Write  int    `json:"write"`
	Locked int    `json:"locked"`
	VolID  string `json:"volumeid,omitempty"`
	Owner  string `json:"owner,omitempty"`
	Group  string `json:"group,omitempty"`
	Perms  string `json:"perms,omitempty"`
}

func buildElfEntry(root, abs string, info fs.FileInfo) elfEntry {
	rel, _ := filepath.Rel(root, abs)
	if rel == "." {
		rel = ""
	}
	parentRel, _ := filepath.Rel(root, filepath.Dir(abs))
	if parentRel == "." {
		parentRel = ""
	}

	e := elfEntry{
		Name:   info.Name(),
		Hash:   elfHash(rel),
		Ts:     info.ModTime().Unix(),
		Size:   info.Size(),
		Read:   1,
		Write:  1,
		Locked: 0,
		Perms:  fmt.Sprintf("%04o", info.Mode().Perm()),
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		if u, err := user.LookupId(strconv.Itoa(int(stat.Uid))); err == nil {
			e.Owner = u.Username
		} else {
			e.Owner = strconv.Itoa(int(stat.Uid))
		}
		if g, err := user.LookupGroupId(strconv.Itoa(int(stat.Gid))); err == nil {
			e.Group = g.Name
		} else {
			e.Group = strconv.Itoa(int(stat.Gid))
		}
	}

	if rel == "" {
		e.Name = "Root"
		e.VolID = volID
	} else {
		e.PHash = elfHash(parentRel)
	}

	if info.IsDir() {
		e.Mime = "directory"
		e.Size = 0
		if hasSub, _ := hasSubDirs(abs); hasSub {
			e.Dirs = 1
		}
	} else {
		ext := filepath.Ext(info.Name())
		mt := mime.TypeByExtension(ext)
		if mt == "" {
			mt = "application/octet-stream"
		}
		e.Mime = mt
	}

	return e
}

func hasSubDirs(dir string) (bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	for _, d := range entries {
		if d.IsDir() {
			return true, nil
		}
	}
	return false, nil
}

func listElfDir(root, dir string) ([]elfEntry, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var result []elfEntry
	for _, d := range entries {
		info, err := d.Info()
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		result = append(result, buildElfEntry(root, filepath.Join(dir, d.Name()), info))
	}
	sort.Slice(result, func(i, j int) bool {
		if (result[i].Mime == "directory") != (result[j].Mime == "directory") {
			return result[i].Mime == "directory"
		}
		return strings.ToLower(result[i].Name) < strings.ToLower(result[j].Name)
	})
	return result, nil
}

func (h *ElfinderHandler) siteContext(c *fiber.Ctx) (*models.Website, string, error) {
	var id uint
	if _, err := fmt.Sscanf(c.Params("id"), "%d", &id); err != nil || id == 0 {
		return nil, "", fmt.Errorf("invalid id")
	}
	site, err := h.websiteService.Find(id)
	if err != nil {
		return nil, "", fmt.Errorf("website not found")
	}
	root := site.RootPath
	if root == "" {
		root = strings.TrimSuffix(h.base.Config.Paths.DefaultSiteRoot, "/") + "/" + site.Name
	}
	// File manager root is the platform home (parent of htdocs), not the web root.
	platformHome := root
	clean := filepath.Clean(root)
	if filepath.Base(clean) == "htdocs" {
		platformHome = filepath.Dir(clean)
	}
	abs, _ := filepath.Abs(platformHome)
	return site, abs, nil
}

func (h *ElfinderHandler) resolveTarget(root, hash string) (string, error) {
	if hash == "" {
		return root, nil
	}
	rel, err := elfUnhash(hash)
	if err != nil {
		return "", err
	}
	return elfSafe(root, rel)
}

func (h *ElfinderHandler) rootEntry(root string) elfEntry {
	info, err := os.Stat(root)
	if err != nil {
		return elfEntry{Name: "Root", Hash: elfHash(""), Mime: "directory", Read: 1, Write: 1, VolID: volID}
	}
	return buildElfEntry(root, root, info)
}

// Connector dispatches file manager commands.
func (h *ElfinderHandler) Connector(c *fiber.Ctx) error {
	site, root, err := h.siteContext(c)
	if err != nil {
		return c.Status(400).JSON(publicError(c, err))
	}
	if h.base.Config.App.Separated {
		return proxySiteFiles(c, site, root)
	}
	return h.fileCommand(c, site, root)
}

func validateFileRequest(c *fiber.Ctx) error {
	if c.Method() == fiber.MethodPost {
		return nil
	}
	if c.Method() != fiber.MethodGet {
		return fiber.ErrMethodNotAllowed
	}
	if len(c.Body()) != 0 {
		return fiber.ErrBadRequest
	}
	switch c.Query("cmd") {
	case "open", "tree", "parents", "ls", "get", "search", "size", "file":
		return nil
	default:
		return fiber.ErrMethodNotAllowed
	}
}

func (h *ElfinderHandler) fileCommand(c *fiber.Ctx, site *models.Website, root string) error {
	if err := validateFileRequest(c); err != nil {
		return err
	}
	cmd := c.FormValue("cmd", c.Query("cmd"))
	switch cmd {
	case "open":
		return h.cmdOpen(c, root)
	case "tree":
		return h.cmdTree(c, root)
	case "parents":
		return h.cmdParents(c, root)
	case "ls":
		return h.cmdLs(c, root)
	case "mkdir", "mkfile":
		return h.cmdCreate(c, site, root, cmd == "mkdir")
	case "rename":
		return h.cmdRename(c, site, root)
	case "rm":
		return h.cmdRm(c, site, root)
	case "upload-chunk":
		return h.uploadChunk(c, root)
	case "upload":
		return h.cmdUpload(c, site, root)
	case "get":
		return h.cmdGet(c, root)
	case "put":
		return h.cmdPut(c, site, root)
	case "paste":
		return h.cmdPaste(c, site, root)
	case "search":
		return h.cmdSearch(c, root)
	case "size":
		return h.cmdSize(c, root)
	case "file":
		return h.cmdFile(c, root)
	case "chmod":
		return h.cmdChmod(c, site, root)
	case "archive":
		return h.cmdArchive(c, site, root)
	case "extract":
		return h.cmdExtract(c, site, root)
	default:
		return c.JSON(fiber.Map{"error": "unknown command: " + cmd})
	}
}

func (h *ElfinderHandler) cmdOpen(c *fiber.Ctx, root string) error {
	init := c.FormValue("init", c.Query("init"))
	target := c.FormValue("target", c.Query("target"))

	dir := root
	if init != "1" && target != "" {
		d, err := h.resolveTarget(root, target)
		if err != nil {
			return c.JSON(fiber.Map{"error": "Folder unavailable. Refresh the file list."})
		}
		dir = d
	}

	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return c.JSON(fiber.Map{"error": "Folder unavailable. Refresh the file list."})
	}
	files, err := listElfDir(root, dir)
	if err != nil {
		return c.JSON(fiber.Map{"error": "Cannot read this folder. Check its permissions."})
	}
	cwd := buildElfEntry(root, dir, info)

	var allFiles []elfEntry
	if init == "1" {
		rootE := h.rootEntry(root)
		allFiles = append(allFiles, rootE)
	}
	allFiles = append(allFiles, files...)

	resp := fiber.Map{
		"cwd":     cwd,
		"files":   allFiles,
		"options": elfOptions(root, dir, c.Params("id")),
	}
	if init == "1" {
		resp["api"] = "2.1"
		resp["uplMaxSize"] = "128M"
		resp["netDrivers"] = []string{}
	}
	return c.JSON(resp)
}

func elfOptions(root, dir, siteID string) fiber.Map {
	rel, _ := filepath.Rel(root, dir)
	if rel == "." {
		rel = "/"
	} else {
		rel = "/" + rel
	}
	return fiber.Map{
		"path":      rel,
		"separator": string(filepath.Separator),
		"url":       "/websites/" + siteID + "/elfinder?cmd=file&target=",
		"tmbUrl":    "",
		"disabled":  []string{},
		"archivers": fiber.Map{"create": []string{"application/zip"}, "extract": []string{"application/zip", "application/x-gzip", "application/x-tar"}},
	}
}

func elfSubdirs(root, dir string) ([]elfEntry, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	tree := []elfEntry{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		tree = append(tree, buildElfEntry(root, filepath.Join(dir, entry.Name()), info))
	}
	return tree, nil
}

func (h *ElfinderHandler) cmdTree(c *fiber.Ctx, root string) error {
	dir, err := h.resolveTarget(root, c.FormValue("target"))
	if err != nil {
		return c.JSON(fiber.Map{"error": "Folder unavailable."})
	}
	tree, err := elfSubdirs(root, dir)
	if err != nil {
		return c.JSON(fiber.Map{"error": "Cannot list subfolders. Check folder permissions."})
	}
	return c.JSON(fiber.Map{"tree": tree})
}

func (h *ElfinderHandler) cmdParents(c *fiber.Ctx, root string) error {
	dir, err := h.resolveTarget(root, c.FormValue("target"))
	if err != nil {
		return c.JSON(fiber.Map{"error": "Folder unavailable."})
	}
	tree := []elfEntry{}
	for dir != root && pathWithinRoot(root, dir) {
		dir = filepath.Dir(dir)
		dirs, err := elfSubdirs(root, dir)
		if err != nil {
			return c.JSON(fiber.Map{"error": "Cannot read the parent folder."})
		}
		tree = append(tree, dirs...)
	}
	return c.JSON(fiber.Map{"tree": tree})
}

func (h *ElfinderHandler) cmdLs(c *fiber.Ctx, root string) error {
	dir, err := h.resolveTarget(root, c.FormValue("target"))
	if err != nil {
		return c.JSON(fiber.Map{"error": "Folder unavailable."})
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return c.JSON(fiber.Map{"error": "Cannot read this folder. Check its permissions."})
	}
	names := make([]string, 0, len(entries))
	for _, d := range entries {
		names = append(names, d.Name())
	}
	return c.JSON(fiber.Map{"list": names})
}

func validEntryName(name string) bool {
	return strings.TrimSpace(name) != "" && name != "." && name != ".." &&
		!strings.ContainsAny(name, "/\x00")
}

func entryError(c *fiber.Ctx, err error, fallback string) error {
	if os.IsExist(err) {
		return c.JSON(fiber.Map{"error": "That name is already in use. Choose another name."})
	}
	return c.JSON(fiber.Map{"error": fallback})
}

func (h *ElfinderHandler) cmdCreate(c *fiber.Ctx, site *models.Website, root string, folder bool) error {
	dir, err := h.resolveTarget(root, c.FormValue("target", c.Query("target")))
	name := c.FormValue("name", c.Query("name"))
	if err != nil || !validEntryName(name) {
		return c.JSON(fiber.Map{"error": "Choose a valid folder and enter a name without slashes."})
	}
	path := filepath.Join(dir, name)
	if err := ensureCreatablePathWithinRoot(root, path); err != nil {
		return c.JSON(fiber.Map{"error": "Invalid creation destination."})
	}
	if err := h.createForSite(c.Context(), site, path, folder); err != nil {
		return entryError(c, err, "Could not create the item. Check the name and folder permissions.")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return c.JSON(fiber.Map{"error": "Could not verify the new item. Refresh the folder."})
	}
	return c.JSON(fiber.Map{"added": []elfEntry{buildElfEntry(root, path, info)}})
}

func (h *ElfinderHandler) cmdRename(c *fiber.Ctx, site *models.Website, root string) error {
	target := c.FormValue("target", c.Query("target"))
	name := c.FormValue("name", c.Query("name"))
	abs, err := h.resolveTarget(root, target)
	if err != nil || abs == root || !validEntryName(name) {
		return c.JSON(fiber.Map{"error": "Select a valid item and enter a name without slashes."})
	}
	newPath := filepath.Join(filepath.Dir(abs), name)
	if err := ensureCreatablePathWithinRoot(root, newPath); err != nil {
		return c.JSON(fiber.Map{"error": "Invalid rename destination."})
	}
	if err := h.renameForSite(c.Context(), site, abs, newPath); err != nil {
		return entryError(c, err, "Could not rename the item. Check the name and folder permissions.")
	}
	info, err := os.Lstat(newPath)
	if err != nil {
		return c.JSON(fiber.Map{"error": "Could not verify the renamed item. Refresh the folder."})
	}
	return c.JSON(fiber.Map{"added": []elfEntry{buildElfEntry(root, newPath, info)}, "removed": []string{target}})
}

// Keep repeated selections intact for both URL-encoded and multipart clients.
func elfTargets(c *fiber.Ctx, allowSingle bool) []string {
	var targets []string
	if strings.HasPrefix(c.Get("Content-Type"), "multipart/form-data") {
		if form, err := c.MultipartForm(); err == nil {
			targets = form.Value["targets[]"]
		}
	} else {
		args := c.Request().PostArgs()
		if c.Method() == fiber.MethodGet {
			args = c.Request().URI().QueryArgs()
		}
		for _, value := range args.PeekMulti("targets[]") {
			targets = append(targets, string(value))
		}
	}
	if len(targets) == 0 && allowSingle {
		if target := c.FormValue("target"); target != "" {
			return []string{target}
		}
	}
	return targets
}

func (h *ElfinderHandler) cmdRm(c *fiber.Ctx, site *models.Website, root string) error {
	targets := elfTargets(c, false)
	removed := make([]string, 0, len(targets))
	for _, hash := range targets {
		abs, err := h.resolveTarget(root, hash)
		if err != nil || abs == root || h.removePathForSite(c.Context(), site, abs) != nil {
			return c.JSON(fiber.Map{"removed": removed, "error": "Deletion stopped. Check the remaining items and folder permissions."})
		}
		removed = append(removed, hash)
	}
	if len(removed) == 0 {
		return c.JSON(fiber.Map{"error": "Select an item to delete."})
	}
	return c.JSON(fiber.Map{"removed": removed})
}

func (h *ElfinderHandler) cmdUpload(c *fiber.Ctx, site *models.Website, root string) error {
	target := c.FormValue("target")
	dir, err := h.resolveTarget(root, target)
	if err != nil {
		return c.JSON(fiber.Map{"error": "Upload folder unavailable. Refresh the file list."})
	}
	form, err := c.MultipartForm()
	if err != nil {
		return c.JSON(fiber.Map{"error": "no files"})
	}

	var added []elfEntry
	files := form.File["upload[]"]
	overwrite := len(files) == 1 && c.FormValue("overwrite") == "1"
	for _, fh := range files {
		name := filepath.Base(fh.Filename)
		if name == "." || name == ".." {
			return c.JSON(fiber.Map{"error": "Could not save the uploaded file"})
		}
		dest := filepath.Join(dir, name)
		if ensureCreatablePathWithinRoot(root, dest) != nil {
			return c.JSON(fiber.Map{"error": "Could not save the uploaded file"})
		}
		src, err := fh.Open()
		if err != nil {
			return c.JSON(fiber.Map{"error": "Could not save the uploaded file"})
		}
		if h.canRunAsSiteUser(site) {
			err = checkUploadTarget(dest, overwrite)
			if err == nil {
				var content []byte
				content, err = io.ReadAll(src)
				if err == nil {
					err = h.writeFileForSite(c.Context(), site, dest, content, 0o664, overwrite)
				}
			}
		} else {
			err = uploadWhole(root, dest, fh.Size, src, overwrite)
		}
		_ = src.Close()
		if err == os.ErrExist {
			return uploadConflict(c)
		}
		if err != nil {
			return c.JSON(fiber.Map{"error": "Could not save the uploaded file"})
		}
		info, err := os.Stat(dest)
		if err != nil {
			return c.JSON(fiber.Map{"error": "Could not verify the uploaded file. Refresh the folder."})
		}
		added = append(added, buildElfEntry(root, dest, info))
	}
	if len(added) == 0 {
		return c.JSON(fiber.Map{"error": "No files saved"})
	}
	return c.JSON(fiber.Map{"added": added})
}

// URL-encoded editor contents can expand to three times the UTF-8 size.
// Leave room for the path, CSRF token and other fields under a 1 MiB proxy.
const editorLimit = 256 << 10
const editorLimitMessage = "The editor supports up to 256 KiB. Download larger files and upload your changes."

func (h *ElfinderHandler) cmdGet(c *fiber.Ctx, root string) error {
	target := c.FormValue("target", c.Query("target"))
	abs, err := h.resolveTarget(root, target)
	if err != nil {
		return c.JSON(fiber.Map{"error": "File unavailable. Refresh the file list."})
	}
	data, err := readEditorFile(abs)
	if err != nil {
		return c.JSON(publicError(c, err))
	}
	return c.JSON(fiber.Map{"content": string(data), "revision": editorRevision(data)})
}

func editorRevision(data []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func readEditorFile(abs string) ([]byte, error) {
	f, err := os.OpenFile(abs, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, fmt.Errorf("Cannot open this file for editing.")
	}
	defer f.Close()
	return readEditorText(f)
}

func readEditorText(f *os.File) ([]byte, error) {
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return nil, fmt.Errorf("Select a regular file without additional links.")
	}
	data, err := io.ReadAll(io.LimitReader(f, editorLimit+1))
	if len(data) > editorLimit {
		return nil, fmt.Errorf(editorLimitMessage)
	}
	if err != nil || !utf8.Valid(data) {
		return nil, fmt.Errorf("Cannot read this file as UTF-8 text.")
	}
	return data, nil
}

func (h *ElfinderHandler) cmdPut(c *fiber.Ctx, site *models.Website, root string) error {
	if c.Method() != fiber.MethodPost || !submittedField(c, "content") {
		return c.JSON(fiber.Map{"error": "Missing editor content."})
	}
	content := c.FormValue("content")
	if len(content) > editorLimit {
		return c.JSON(fiber.Map{"error": editorLimitMessage})
	}
	abs, err := h.resolveTarget(root, c.FormValue("target"))
	if err != nil || !utf8.ValidString(content) {
		return c.JSON(fiber.Map{"error": "Invalid editor target or text."})
	}
	// Each panel request runs in a separate worker. Hold the file lock
	// from the revision check through publication, then release on close.
	if !submittedField(c, "revision") || c.FormValue("revision") == "" {
		return c.JSON(fiber.Map{"error": "Missing file revision. Copy your edits and reopen the file before saving."})
	}
	lock, err := os.OpenFile(abs, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return c.JSON(fiber.Map{"error": "Cannot open this file for editing."})
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return c.JSON(fiber.Map{"error": "File is busy. Your edits have not been saved."})
	}
	// A previous save may have replaced the file between opening and locking it.
	current, err := readEditorText(lock)
	locked, statErr := lock.Stat()
	onDisk, pathErr := os.Lstat(abs)
	if err != nil || statErr != nil || pathErr != nil || !os.SameFile(locked, onDisk) || editorRevision(current) != c.FormValue("revision") {
		return c.JSON(fiber.Map{"error": "File changed on disk. Copy your edits and reopen the file to compare."})
	}
	if h.base == nil || h.base.Config.Features.PlatformMode == "dryrun" {
		// The managed worker is already running as the site user.
		err = uploadWhole(root, abs, int64(len(content)), strings.NewReader(content), true)
	} else {
		err = h.writeFileForSite(c.Context(), site, abs, []byte(content), 0664, true)
	}
	if err != nil {
		return c.JSON(fiber.Map{"error": "Could not save this file. Check permissions and available disk space."})
	}
	info, err := os.Stat(abs)
	if err != nil {
		return c.JSON(fiber.Map{"error": "Could not verify the saved file. Refresh the folder before retrying."})
	}
	return c.JSON(fiber.Map{"changed": []elfEntry{buildElfEntry(root, abs, info)}, "revision": editorRevision([]byte(content))})
}

func (h *ElfinderHandler) cmdPaste(c *fiber.Ctx, site *models.Website, root string) error {
	dst := c.FormValue("dst")
	cut := c.FormValue("cut") == "1"
	targets := elfTargets(c, false)

	destDir, err := h.resolveTarget(root, dst)
	if err != nil || len(targets) == 0 {
		return c.JSON(fiber.Map{"error": "Select items and a valid destination folder."})
	}
	resolvedDest, err := realPath(destDir)
	if err != nil {
		return c.JSON(fiber.Map{"error": "Destination folder is unavailable."})
	}

	var added []elfEntry
	var removed []string
	for _, hash := range targets {
		srcPath, err := h.resolveTarget(root, hash)
		if err != nil || srcPath == root {
			return c.JSON(fiber.Map{"error": "The selected item is unavailable."})
		}
		src, err := os.Lstat(srcPath)
		if err != nil {
			return c.JSON(fiber.Map{"error": "The selected item is unavailable."})
		}
		if src.IsDir() && insideDirectory(src, resolvedDest) {
			return c.JSON(fiber.Map{"error": "Choose a destination outside the selected folder."})
		}
		dstPath, err := nextAvailablePath(filepath.Join(destDir, filepath.Base(srcPath)))
		if err != nil || ensureCreatablePathWithinRoot(root, dstPath) != nil {
			return c.JSON(fiber.Map{"error": "Invalid paste destination."})
		}
		if cut {
			if err := h.renameForSite(c.Context(), site, srcPath, dstPath); err != nil {
				return entryError(c, err, "Could not move the item. Check folder permissions.")
			}
			removed = append(removed, hash)
		} else if err := h.copyPathForSite(c.Context(), site, srcPath, dstPath); err != nil {
			return entryError(c, err, "Copy stopped. Check permissions, symbolic links and available space.")
		}
		info, err := os.Lstat(dstPath)
		if err != nil {
			return c.JSON(fiber.Map{"error": "Could not verify the pasted item. Refresh the folder."})
		}
		added = append(added, buildElfEntry(root, dstPath, info))
	}
	return c.JSON(fiber.Map{"added": added, "removed": removed})
}

// Compare directory identities along the resolved path so aliases and case
// differences cannot hide a destination inside the source.
func insideDirectory(src os.FileInfo, dir string) bool {
	for {
		info, err := os.Stat(dir)
		if err != nil || os.SameFile(src, info) {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

func (h *ElfinderHandler) cmdSearch(c *fiber.Ctx, root string) error {
	q := strings.ToLower(c.FormValue("q", c.Query("q")))
	target := c.FormValue("target", c.Query("target"))
	dir, err := h.resolveTarget(root, target)
	if err != nil {
		return c.JSON(fiber.Map{"error": "Search folder unavailable."})
	}

	var results []elfEntry
	const max = 200
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if len(results) >= max {
			return filepath.SkipAll
		}
		if err != nil {
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.Contains(strings.ToLower(d.Name()), q) {
			info, err := d.Info()
			if err == nil {
				results = append(results, buildElfEntry(root, path, info))
			}
		}
		return nil
	})
	if results == nil {
		results = []elfEntry{}
	}
	return c.JSON(fiber.Map{"files": results})
}

func (h *ElfinderHandler) cmdSize(c *fiber.Ctx, root string) error {
	targets := elfTargets(c, true)
	var total int64
	for _, hash := range targets {
		abs, err := h.resolveTarget(root, hash)
		if err != nil {
			return c.JSON(fiber.Map{"error": "The selected item is unavailable."})
		}
		err = filepath.WalkDir(abs, func(_ string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := d.Info()
			if err == nil && !info.IsDir() {
				total += info.Size()
			}
			return err
		})
		if err != nil {
			return c.JSON(fiber.Map{"error": "Cannot calculate the full size. Check folder permissions."})
		}
	}
	return c.JSON(fiber.Map{"size": total})
}

func (h *ElfinderHandler) cmdFile(c *fiber.Ctx, root string) error {
	target := c.FormValue("target", c.Query("target"))
	abs, err := h.resolveTarget(root, target)
	if err != nil {
		return c.Status(400).SendString("File unavailable.")
	}
	info, err := os.Stat(abs)
	if err != nil || !info.Mode().IsRegular() {
		return c.Status(404).SendString("not found")
	}
	dl := c.Query("download") == "1"
	if dl {
		return c.Download(abs, filepath.Base(abs))
	}
	return c.SendFile(abs)
}

func elfCopyPath(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	mode := info.Mode().Perm()
	if info.IsDir() {
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		// Populate privately before restoring even read-only directory modes.
		if err := os.Mkdir(dst, 0o700); err != nil {
			return err
		}
		for _, entry := range entries {
			if err := elfCopyPath(filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name())); err != nil {
				return err
			}
		}
		return os.Chmod(dst, mode)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("only regular files and directories can be copied")
	}
	in, err := os.OpenFile(src, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	if current, err := in.Stat(); err != nil || !os.SameFile(info, current) {
		return fmt.Errorf("copy source changed")
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err == nil {
		err = out.Chmod(mode)
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	return err
}

func nextAvailablePath(path string) (string, error) {
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return path, nil
	} else if err != nil {
		return "", err
	}

	dir := filepath.Dir(path)
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	name := strings.TrimSuffix(base, ext)
	if ext == ".gz" && strings.HasSuffix(strings.ToLower(base), ".tar.gz") {
		ext = ".tar.gz"
		name = strings.TrimSuffix(base, ext)
	}

	for i := 1; i < 10000; i++ {
		candidate := filepath.Join(dir, fmt.Sprintf("%s(%d)%s", name, i, ext))
		if _, err := os.Lstat(candidate); os.IsNotExist(err) {
			return candidate, nil
		} else if err != nil {
			return "", err
		}
	}
	return "", fmt.Errorf("unable to determine available name")
}

func (h *ElfinderHandler) cmdChmod(c *fiber.Ctx, site *models.Website, root string) error {
	targets := elfTargets(c, true)
	if len(targets) == 0 {
		return c.JSON(fiber.Map{"error": "Select an item to change permissions."})
	}
	mode := c.FormValue("mode", c.Query("mode"))
	perm, err := strconv.ParseUint(mode, 8, 9)
	if err != nil || len(mode) < 3 || len(mode) > 4 {
		return c.JSON(fiber.Map{"error": "Use a permission mode from 000 to 777, such as 0644."})
	}
	var changed []elfEntry
	for _, hash := range targets {
		abs, err := h.resolveTarget(root, hash)
		if err != nil || abs == root {
			return c.JSON(fiber.Map{"error": "Select an existing file or folder."})
		}
		info, err := os.Lstat(abs)
		if err != nil || (!info.IsDir() && !info.Mode().IsRegular()) {
			return c.JSON(fiber.Map{"error": "Permissions can only be changed on regular files and folders."})
		}
		if err := h.chmodForSite(c.Context(), site, abs, os.FileMode(perm)); err != nil {
			return c.JSON(fiber.Map{"error": "Could not change permissions. Check ownership and access."})
		}
		updated, err := os.Lstat(abs)
		if err != nil || !os.SameFile(info, updated) || updated.Mode().Perm() != os.FileMode(perm) {
			return c.JSON(fiber.Map{"error": "Could not verify permissions. Refresh the folder."})
		}
		changed = append(changed, buildElfEntry(root, abs, updated))
	}
	return c.JSON(fiber.Map{"changed": changed})
}

func (h *ElfinderHandler) cmdArchive(c *fiber.Ctx, site *models.Website, root string) error {
	targets := elfTargets(c, false)
	if len(targets) == 0 {
		return c.JSON(fiber.Map{"error": "no targets"})
	}
	name := strings.TrimSpace(c.FormValue("name", c.Query("name")))
	if name == "" {
		name = "archive.zip"
	}
	if !strings.HasSuffix(strings.ToLower(name), ".zip") {
		name += ".zip"
	}
	if !validEntryName(name) {
		return c.JSON(fiber.Map{"error": "Enter an archive name without slashes."})
	}
	var parentDir string
	var names []string
	for _, hash := range targets {
		abs, err := h.resolveTarget(root, hash)
		if err != nil || abs == root {
			return c.JSON(fiber.Map{"error": "An item is unavailable. Refresh the selection before compressing."})
		}
		if parentDir == "" {
			parentDir = filepath.Dir(abs)
		}
		rel, err := filepath.Rel(parentDir, abs)
		if err != nil || !filepath.IsLocal(rel) {
			return c.JSON(fiber.Map{"error": "Select items from the same folder."})
		}
		names = append(names, rel)
	}
	archivePath := filepath.Join(parentDir, name)
	if err := ensureCreatablePathWithinRoot(root, archivePath); err != nil {
		return c.JSON(fiber.Map{"error": "Invalid archive destination."})
	}
	if err := writeZipArchive(root, archivePath, parentDir, names); err != nil {
		return c.JSON(publicError(c, err))
	}
	if err := h.ensureOwnedBySiteUser(c.Context(), site, archivePath); err != nil {
		return c.JSON(fiber.Map{"error": "Archive created, but ownership could not be set."})
	}
	info, err := os.Stat(archivePath)
	if err != nil {
		return c.JSON(fiber.Map{"error": "Could not verify the archive. Refresh the folder."})
	}
	entry := buildElfEntry(root, archivePath, info)
	return c.JSON(fiber.Map{"added": []elfEntry{entry}})
}

func (h *ElfinderHandler) cmdExtract(c *fiber.Ctx, site *models.Website, root string) error {
	targets := elfTargets(c, true)
	if len(targets) == 0 {
		return c.JSON(fiber.Map{"error": "no targets"})
	}

	var added []elfEntry
	for _, hash := range targets {
		abs, err := h.resolveTarget(root, hash)
		if err != nil {
			return c.JSON(fiber.Map{"error": "Archive unavailable. Refresh the selection."})
		}
		info, err := os.Lstat(abs)
		if err != nil || !info.Mode().IsRegular() {
			return c.JSON(fiber.Map{"error": "Select a regular archive file."})
		}
		destDir, err := uniqueExtractDir(filepath.Dir(abs), info.Name())
		if err != nil {
			return c.JSON(fiber.Map{"error": "Could not select an extraction folder."})
		}
		if err := ensureCreatablePathWithinRoot(root, destDir); err != nil {
			return c.JSON(fiber.Map{"error": "Invalid extraction folder."})
		}
		err = extractUpload(root, abs, destDir)
		if err != nil {
			return c.JSON(publicError(c, err))
		}
		extractedInfo, statErr := os.Stat(destDir)
		if statErr != nil || h.ensureOwnedBySiteUser(c.Context(), site, destDir) != nil {
			return c.JSON(fiber.Map{"error": "Could not verify the extracted folder and its ownership."})
		}
		added = append(added, buildElfEntry(root, destDir, extractedInfo))
	}
	return c.JSON(fiber.Map{"added": added})
}

func uniqueExtractDir(parentDir, archiveName string) (string, error) {
	base := archiveName
	lower := strings.ToLower(base)
	switch {
	case strings.HasSuffix(lower, ".tar.gz"):
		base = base[:len(base)-7]
	case strings.HasSuffix(lower, ".tgz"):
		base = base[:len(base)-4]
	case strings.HasSuffix(lower, ".zip"), strings.HasSuffix(lower, ".tar"):
		base = base[:len(base)-4]
	}
	base = strings.TrimSpace(base)
	if base == "" || base == "." || base == ".." {
		base = "extracted"
	}
	dest := filepath.Join(parentDir, base)
	if _, err := os.Stat(dest); os.IsNotExist(err) {
		return dest, nil
	}
	for i := 2; i < 1000; i++ {
		candidate := filepath.Join(parentDir, fmt.Sprintf("%s-%d", base, i))
		if _, err := os.Stat(candidate); os.IsNotExist(err) {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("unable to choose extract directory")
}

func writeZipArchive(home, zipPath, parentDir string, names []string) error {
	tenant, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer tenant.Close()
	parent, err := filepath.Rel(home, parentDir)
	if err != nil {
		return err
	}
	base, err := tenant.OpenRoot(parent)
	if err != nil {
		return err
	}
	defer base.Close()
	name := filepath.Base(zipPath)
	out, err := base.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return fmt.Errorf("create archive (choose a new name if it exists): %w", err)
	}
	done := false
	defer func() {
		out.Close()
		if !done {
			_ = base.Remove(name)
		}
	}()
	zw := zip.NewWriter(out)
	for _, entry := range names {
		if !filepath.IsLocal(entry) || entry == "." || filepath.Clean(entry) == name {
			return fmt.Errorf("invalid archive selection")
		}
		if err := addPathToZip(zw, base, entry); err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	done = true
	return nil
}

func addPathToZip(zw *zip.Writer, base *os.Root, rel string) error {
	info, err := base.Lstat(rel)
	if err != nil {
		return err
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return fmt.Errorf("cannot archive links or special files: %s", rel)
	}
	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	header.Name = filepath.ToSlash(rel)
	if info.IsDir() {
		header.Name += "/"
		if _, err := zw.CreateHeader(header); err != nil {
			return err
		}
		entries, err := fs.ReadDir(base.FS(), filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		for _, item := range entries {
			if err := addPathToZip(zw, base, filepath.Join(rel, item.Name())); err != nil {
				return err
			}
		}
		return nil
	}
	in, err := base.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	current, err := in.Stat()
	if err != nil || !os.SameFile(info, current) {
		return fmt.Errorf("archive source changed: %s", rel)
	}
	header.Method = zip.Deflate
	writer, err := zw.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = io.Copy(writer, in)
	return err
}

// Anchor both source and destination to the platform home, including while
// unpacking. Never truncate pre-existing files or follow a link outside it.
func extractUpload(home, archive, dest string) error {
	tenant, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer tenant.Close()
	source, err := filepath.Rel(home, archive)
	if err != nil {
		return err
	}
	dir, err := filepath.Rel(home, dest)
	if err != nil {
		return err
	}
	f, err := tenant.OpenFile(source, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("select a regular archive")
	}
	if err := tenant.Mkdir(dir, 0700); err != nil {
		return err
	}
	done := false
	defer func() {
		if !done {
			_ = tenant.RemoveAll(dir)
		}
	}()
	root, err := tenant.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	lower := strings.ToLower(source)
	budget := archiveBudget{files: 100000, bytes: 4 << 30}
	switch {
	case strings.HasSuffix(lower, ".zip"):
		reader, err := zip.NewReader(f, info.Size())
		if err != nil {
			return err
		}
		for _, entry := range reader.File {
			if entry.UncompressedSize64 > uint64(budget.bytes) {
				return fmt.Errorf("archive exceeds extraction size limit")
			}
			if !entry.Mode().IsRegular() && !entry.Mode().IsDir() {
				return fmt.Errorf("archive contains a link or special file")
			}
			rc, err := entry.Open()
			if err != nil {
				return err
			}
			err = budget.write(root, entry.Name, entry.Mode(), int64(entry.UncompressedSize64), rc)
			rc.Close()
			if err != nil {
				return err
			}
		}
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"), strings.HasSuffix(lower, ".tar"):
		var stream io.Reader = f
		if !strings.HasSuffix(lower, ".tar") {
			gz, err := gzip.NewReader(f)
			if err != nil {
				return err
			}
			defer gz.Close()
			stream = gz
		}
		reader := tar.NewReader(stream)
		for {
			hdr, err := reader.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
			if hdr.Typeflag != tar.TypeDir && hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
				return fmt.Errorf("archive contains a link or special file")
			}
			if err := budget.write(root, hdr.Name, hdr.FileInfo().Mode(), hdr.Size, reader); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("unsupported archive format")
	}
	handle, err := root.Open(".")
	if err != nil {
		return err
	}
	defer handle.Close()
	if err := handle.Chmod(0755); err != nil {
		return err
	}
	done = true
	return nil
}

type archiveBudget struct {
	files int
	bytes int64
}

func (b *archiveBudget) write(root *os.Root, raw string, mode os.FileMode, size int64, src io.Reader) error {
	if !filepath.IsLocal(raw) || strings.Contains(raw, "\\") || strings.Contains("/"+raw+"/", "/../") {
		return fmt.Errorf("unsafe archive path")
	}
	if b.files <= 0 || size < 0 || size > b.bytes {
		return fmt.Errorf("archive exceeds file count or size limit")
	}
	b.files--
	b.bytes -= size
	name := filepath.Clean(raw)
	if mode.IsDir() {
		return root.MkdirAll(name, 0755)
	}
	if err := root.MkdirAll(filepath.Dir(name), 0755); err != nil {
		return err
	}
	out, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode.Perm()&0755)
	if err != nil {
		return err
	}
	n, writeErr := io.Copy(out, io.LimitReader(src, size+1))
	closeErr := out.Close()
	if writeErr != nil {
		return writeErr
	}
	if n != size {
		return fmt.Errorf("invalid archive member size")
	}
	return closeErr
}

func (h *ElfinderHandler) siteUsername(site *models.Website) string {
	if site == nil || site.SiteUser == nil || strings.TrimSpace(site.SiteUser.Username) == "" {
		return ""
	}
	return strings.TrimSpace(site.SiteUser.Username)
}

func (h *ElfinderHandler) canRunAsSiteUser(site *models.Website) bool {
	if h.siteUsername(site) == "" || h.runner == nil || h.platform == nil {
		return false
	}
	if h.base.Config.Features.PlatformMode == "dryrun" {
		return false
	}
	return h.platform.Name() == "linux" && strings.TrimSpace(h.base.Config.Paths.RunuserBinary) != ""
}

func (h *ElfinderHandler) runAsSiteUser(ctx context.Context, site *models.Website, binary string, args []string, stdin string) error {
	username := h.siteUsername(site)
	if !h.canRunAsSiteUser(site) {
		return fmt.Errorf("site user execution unavailable")
	}
	runArgs := []string{"-u", username, "--", binary}
	runArgs = append(runArgs, args...)
	_, err := h.runner.Run(ctx, system.CommandRequest{
		Binary:      h.base.Config.Paths.RunuserBinary,
		Args:        runArgs,
		Stdin:       stdin,
		Timeout:     60 * time.Second,
		AuditAction: "filemanager.run_as_site_user",
		ActorUserID: nil,
	})
	return err
}

func (h *ElfinderHandler) ensureOwnedBySiteUser(ctx context.Context, site *models.Website, path string) error {
	username := h.siteUsername(site)
	if username == "" || h.platform == nil {
		return nil
	}
	return h.platform.Users().ChownRecursive(ctx, username, path)
}

func (h *ElfinderHandler) createForSite(ctx context.Context, site *models.Website, path string, folder bool) error {
	if h.canRunAsSiteUser(site) {
		if folder {
			return h.runAsSiteUser(ctx, site, "/bin/mkdir", []string{"-m", "0775", "--", path}, "")
		}
		if err := h.runAsSiteUser(ctx, site, "/bin/dd", []string{"of=" + path, "conv=excl", "count=0", "status=none"}, ""); err != nil {
			return err
		}
		return h.runAsSiteUser(ctx, site, "/bin/chmod", []string{"0664", "--", path}, "")
	}
	if folder {
		if err := os.Mkdir(path, 0o775); err != nil {
			return err
		}
	} else {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o664)
		if err != nil {
			return err
		}
		if err := file.Close(); err != nil {
			return err
		}
	}
	return h.ensureOwnedBySiteUser(ctx, site, path)
}

func (h *ElfinderHandler) chmodForSite(ctx context.Context, site *models.Website, path string, perm os.FileMode) error {
	mode := fmt.Sprintf("%04o", perm.Perm())
	if h.canRunAsSiteUser(site) {
		return h.runAsSiteUser(ctx, site, "/bin/chmod", []string{mode, "--", path}, "")
	}
	if err := os.Chmod(path, perm); err != nil {
		return err
	}
	return h.ensureOwnedBySiteUser(ctx, site, path)
}

func (h *ElfinderHandler) writeFileForSite(ctx context.Context, site *models.Website, path string, content []byte, perm os.FileMode, overwrite bool) error {
	_, statErr := os.Stat(path)
	existed := statErr == nil
	if h.canRunAsSiteUser(site) {
		args := []string{"of=" + path, "status=none"}
		if !overwrite {
			args = append(args, "conv=excl")
		}
		if err := h.runAsSiteUser(ctx, site, "/bin/dd", args, string(content)); err != nil {
			return err
		}
		if existed {
			return nil
		}
		return h.chmodForSite(ctx, site, path, perm)
	}
	if err := os.WriteFile(path, content, perm); err != nil {
		return err
	}
	return h.ensureOwnedBySiteUser(ctx, site, path)
}

func (h *ElfinderHandler) renameForSite(ctx context.Context, site *models.Website, oldPath, newPath string) error {
	if h.canRunAsSiteUser(site) {
		if err := h.runAsSiteUser(ctx, site, "/bin/mv", []string{"-nT", "--", oldPath, newPath}, ""); err != nil {
			return err
		}
		// GNU mv -n succeeds even when it skips an existing destination.
		if _, err := os.Lstat(oldPath); !os.IsNotExist(err) {
			return os.ErrExist
		}
		return nil
	}
	if err := renameNoReplace(oldPath, newPath); err != nil {
		return err
	}
	return h.ensureOwnedBySiteUser(ctx, site, newPath)
}

func (h *ElfinderHandler) removePathForSite(ctx context.Context, site *models.Website, path string) error {
	if h.canRunAsSiteUser(site) {
		return h.runAsSiteUser(ctx, site, "/bin/rm", []string{"-r", "--", path}, "")
	}
	return os.RemoveAll(path)
}

func (h *ElfinderHandler) copyPathForSite(ctx context.Context, site *models.Website, srcPath, dstPath string) error {
	if h.canRunAsSiteUser(site) {
		return h.runAsSiteUser(ctx, site, "/bin/cp", []string{"-a", srcPath, dstPath}, "")
	}
	// Publish one complete item at a time, without replacing a concurrent upload.
	stage, err := os.MkdirTemp(filepath.Dir(dstPath), ".deploycp-copy-")
	if err != nil {
		return err
	}
	defer cleanCopyStage(stage)
	item := filepath.Join(stage, "item")
	if err := elfCopyPath(srcPath, item); err != nil {
		return err
	}
	return h.renameForSite(ctx, site, item, dstPath)
}

// A later copy failure can leave completed read-only subdirectories.
// Only make directories inside the private staging area writable.
func cleanCopyStage(stage string) {
	if os.RemoveAll(stage) == nil {
		return
	}
	root, err := os.OpenRoot(stage)
	if err != nil {
		return
	}
	_ = fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			return root.Chmod(path, 0o700)
		}
		return err
	})
	root.Close()
	_ = os.RemoveAll(stage)
}
