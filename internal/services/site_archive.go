package services

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"deploycp/internal/hostops"
)

func archiveAsSite(ctx context.Context, site *hostops.SiteArchive, dest string, extras map[string]string, mac io.Writer) error {
	out, err := os.CreateTemp(filepath.Dir(dest), ".site-archive-")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	defer out.Close()
	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	defer reader.Close()
	done := make(chan error, 1)
	go func() {
		_, callErr := hostops.Call(ctx, hostops.Request{Operation: "site-archive", Archive: site}, writer)
		writer.Close()
		done <- callErr
	}()
	gz := gzip.NewWriter(io.MultiWriter(out, mac))
	tw := tar.NewWriter(gz)
	err = mergeSiteFiles(tw, tar.NewReader(reader))
	if err == nil {
		_, err = io.Copy(io.Discard, reader)
	}
	reader.Close()
	if err = errors.Join(err, <-done); err != nil {
		return err
	}
	for name, path := range extras {
		if !filepath.IsLocal(name) || !strings.HasPrefix(name, ".deploycp-backup/") {
			return fmt.Errorf("invalid site metadata")
		}
		if err = addTarFile(tw, name, path); err != nil {
			return err
		}
	}
	if err = tw.Close(); err != nil {
		return err
	}
	if err = gz.Close(); err != nil {
		return err
	}
	if err = out.Sync(); err != nil {
		return err
	}
	if err = out.Close(); err != nil {
		return err
	}
	return os.Rename(out.Name(), dest)
}

func mergeSiteFiles(tw *tar.Writer, tr *tar.Reader) error {
	for {
		header, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		rel := filepath.Clean(header.Name)
		if rel == "." && header.Typeflag == tar.TypeDir {
			continue
		}
		if !filepath.IsLocal(rel) || rel == "." || rel == ".deploycp-backup" || strings.HasPrefix(rel, ".deploycp-backup/") || strings.HasPrefix(rel, ".deploycp/deploy/id_deploy") {
			return fmt.Errorf("unsafe site archive member")
		}
		switch header.Typeflag {
		case tar.TypeReg, tar.TypeDir:
		case tar.TypeSymlink:
			if rel == "htdocs" || strings.HasPrefix(rel, "htdocs/") {
				return fmt.Errorf("cannot restore symbolic link %q in htdocs, remove it before backup", rel)
			}
		default:
			return fmt.Errorf("unsupported site file type")
		}
		header.Name = rel
		header.PAXRecords = nil
		if err = tw.WriteHeader(header); err != nil {
			return err
		}
		if _, err = io.Copy(tw, tr); err != nil {
			return err
		}
	}
}

func restoreAsSite(ctx context.Context, ref hostops.SiteRef, src io.Reader, filesOnly bool) error {
	return pipeToHost(ctx, hostops.Request{Operation: "site-restore", Restore: &hostops.Restore{SiteRef: ref}}, func(writer io.Writer) error { return streamDocumentRoot(writer, src, ref, filesOnly) })
}

func pipeToHost(ctx context.Context, req hostops.Request, send func(io.Writer) error) error {
	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() {
		_, err := hostops.Call(ctx, req, reader)
		reader.Close()
		done <- err
	}()
	err = send(writer)
	writer.Close()
	return errors.Join(err, <-done)
}

// streamDocumentRoot keeps connection dumps, logs and private home files out
// of the site process. Only finish the outgoing gzip after verifying the
// source checksum and manifest. A failed producer cannot publish a partial tree.
func streamDocumentRoot(dst io.Writer, src io.Reader, ref hostops.SiteRef, filesOnly bool) error {
	return splitArchive(dst, src, ref, filesOnly, nil)
}

func splitArchive(dst io.Writer, src io.Reader, ref hostops.SiteRef, filesOnly bool, stage *dataStage) error {
	gz, err := gzip.NewReader(src)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	out, err := gzip.NewWriterLevel(dst, gzip.BestSpeed)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(out)
	const name = ".deploycp-backup/manifest.json"
	var manifest platformBackupManifest
	var hasRoot bool
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if !filepath.IsLocal(h.Name) || filepath.Clean(h.Name) != h.Name {
			return fmt.Errorf("invalid archive path")
		}
		switch {
		case h.Name == name:
			if manifest.Version != 0 || h.Typeflag != tar.TypeReg || h.Size > 65536 {
				return fmt.Errorf("invalid backup manifest")
			}
			data, err := io.ReadAll(tr)
			if err != nil || json.Unmarshal(data, &manifest) != nil || manifest.Version != 1 || manifest.PlatformID != ref.ID || manifest.FilesRoot != ref.Home() {
				return fmt.Errorf("backup manifest does not match site")
			}
		case stage != nil && strings.HasPrefix(h.Name, ".deploycp-backup/"):
			if err := stage.extract(h, tr); err != nil {
				return err
			}
		case h.Name == "htdocs" || strings.HasPrefix(h.Name, "htdocs/"):
			if stage != nil && !stage.documents {
				continue
			}
			if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeDir {
				return fmt.Errorf("restore requires regular files and directories in htdocs")
			}
			if h.Name == "htdocs" {
				if hasRoot || h.Typeflag != tar.TypeDir {
					return fmt.Errorf("invalid document root")
				}
				hasRoot = true
			}
			clean := &tar.Header{Name: h.Name, Typeflag: h.Typeflag, Mode: h.Mode & 0777, Size: h.Size}
			if err = tw.WriteHeader(clean); err != nil {
				return err
			}
			if _, err = io.Copy(tw, tr); err != nil {
				return err
			}
		}
	}
	if manifest.Version != 1 {
		return fmt.Errorf("missing backup manifest")
	}
	if stage != nil {
		if stage.documents && !hasRoot {
			return fmt.Errorf("missing document root")
		}
		stage.manifest = manifest
	}
	if !filesOnly && len(manifest.Databases)+len(manifest.Redis) > 0 {
		return fmt.Errorf("select Restore files to leave database and Redis data unchanged")
	}
	if _, err = io.Copy(io.Discard, gz); err != nil {
		return err
	}
	data, err := json.Marshal(platformBackupManifest{Version: 1, PlatformID: ref.ID, FilesRoot: ref.Home()})
	if err != nil {
		return err
	}
	if err = tw.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: int64(len(data))}); err != nil {
		return err
	}
	if _, err = tw.Write(data); err != nil {
		return err
	}
	if err = tw.Close(); err != nil {
		return err
	}
	return out.Close()
}
