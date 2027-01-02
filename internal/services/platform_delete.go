package services

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"deploycp/internal/containers"
	"deploycp/internal/feedback"
	"deploycp/internal/hostops"
	"deploycp/internal/jobs"
	"deploycp/internal/models"
)

type DeleteOptions struct {
	Domain, Backups string
	Docker          bool
}

func (o DeleteOptions) validate(site *models.Website) error {
	if o.Domain == "" || site.ManagedDomain() != o.Domain {
		return errors.New("type the primary domain exactly to confirm permanent deletion")
	}
	switch o.Backups {
	case "keep", "final", "delete":
	default:
		return errors.New("choose what to do with the platform backups")
	}
	if (site.Type == "docker") != o.Docker {
		return errors.New("confirm deletion of this Docker project's volumes and Docker backups")
	}
	return nil
}

// Permanent deletion is deliberately separate from the recoverable
// teardown-managed command. Both recheck dependencies in the transaction.
func (s *WebsiteService) DeletePermanent(ctx context.Context, id uint, o DeleteOptions, ops *PlatformOpsService, actor *uint, ip string) error {
	if !s.cfg.App.Separated || id == 0 || actor == nil {
		return errors.New("managed platform required")
	}
	return jobs.Run(ctx, "site.delete", func(ctx context.Context) (err error) {
		jobs.Resource(ctx, id)
		site, err := s.repo.Find(id)
		if err != nil {
			return err
		}
		if err = o.validate(site); err != nil {
			return err
		}
		ref, err := managedRef(site)
		if err != nil {
			return err
		}
		if err = s.repo.CheckRetirement(site); err != nil {
			return err
		}
		owner := site.SiteUser
		r := &hostops.Retire{SiteRef: ref, User: owner.Username, UID: *owner.UID, GID: *owner.GID}
		call := func(op string) (string, error) {
			return hostops.Call(ctx, hostops.Request{Operation: op, Retire: r}, nil)
		}
		state, err := call("site-purge-check")
		if err != nil {
			return feedback.Failure("DELETE_BLOCKED", "Platform deletion blocked.", "Check site ownership, private groups, system mail, cron jobs, mounted folders, Varnish and managed service configuration.")
		}
		defer func() {
			s.audit.Record(actor, "website.delete", "website", fmt.Sprint(id), ip, map[string]any{"domain": ref.Domain, "backups": o.Backups, "docker": o.Docker, "success": err == nil})
		}()
		// Refuse a redirected or unexpected backup tree before taking anything
		// offline. Repeat the checks on the actual removal, including retries.
		if o.Backups == "delete" && platformBackupFiles(managedBackupRoot, id, false) != nil {
			return fmt.Errorf("cannot safely remove backups. Review panel-backups/site-%d or choose Keep existing backups", id)
		}
		if o.Backups == "final" {
			if state == "resume" {
				return errors.New("the site was already taken offline. Choose Keep existing backups to finish cleanup without another backup")
			}
			jobs.Stage(ctx, "Creating final file backup")
			if ops == nil {
				return errors.New("backup service unavailable")
			}
			if _, err = ops.runCreateBackup(ctx, id, "files", actor, ip); err != nil {
				return feedback.Failure("FINAL_BACKUP", "Final backup failed. Deletion stopped.", "Check backup storage and the current site status before retrying.")
			}
		}
		if state == "docker" {
			jobs.Stage(ctx, "Removing Docker deployment and volumes")
			if !o.Docker {
				return errors.New("Docker confirmation required")
			}
			if err = s.removeDockerProject(ctx, site, actor, ip); err != nil {
				return feedback.Failure("DOCKER_CLEANUP", "Docker cleanup incomplete.", "Check the Docker tab before retrying.")
			}
		}
		jobs.Stage(ctx, "Removing site and account")
		err = s.repo.RetireManaged(site, true, func() error {
			if _, e := call("site-purge"); e != nil {
				return feedback.Failure("DELETE_INCOMPLETE", "Platform cleanup incomplete.", "Check managed services, account ownership and disk permissions, then retry deletion.")
			}
			// Keep the panel record and worker receipt until the selected backup
			// policy completes. A retry may choose to keep remaining files.
			if o.Backups == "delete" && platformBackupFiles(managedBackupRoot, id, true) != nil {
				return feedback.Failure("BACKUP_CLEANUP", "Site removed. Backup cleanup incomplete.", fmt.Sprintf("Review panel-backups/site-%d and retry, or choose Keep existing backups.", id))
			}
			return nil
		})
		if err != nil {
			return err
		}
		_, _ = call("site-purge-ack")
		return nil
	})
}

func (s *WebsiteService) removeDockerProject(ctx context.Context, site *models.Website, actor *uint, ip string) error {
	run := func(action string) (containers.Summary, error) {
		return s.Docker(ctx, site, containers.Request{ID: site.ID, Action: action}, actor, ip)
	}
	status, err := run("purge-check")
	if err != nil {
		return err
	}
	if status.Status == "Busy" {
		return errors.New("Docker project busy")
	}
	if status.Active != "" {
		if _, err = run("remove"); err != nil {
			return err
		}
	}
	_, err = run("purge")
	return err
}

// Never use a path from the database or recurse into an unexpected directory.
func platformBackupFiles(dir string, id uint, remove bool) error {
	if id == 0 {
		return errors.New("missing platform ID")
	}
	parent, e := os.Lstat(dir)
	if e != nil || !parent.IsDir() {
		return errors.New("unsafe backup root")
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return e
	}
	defer root.Close()
	if st, err := root.Stat("."); err != nil || !os.SameFile(parent, st) {
		return errors.New("backup root changed")
	}
	name := fmt.Sprintf("site-%d", id)
	info, e := root.Lstat(name)
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil || !info.IsDir() {
		return errors.New("unsafe backup folder")
	}
	child, e := root.OpenRoot(name)
	if e != nil {
		return e
	}
	defer child.Close()
	if st, err := child.Stat("."); err != nil || !os.SameFile(info, st) {
		return errors.New("backup folder changed")
	}
	files, e := fs.ReadDir(child.FS(), ".")
	if e != nil {
		return e
	}
	for _, file := range files {
		if !file.Type().IsRegular() || !strings.HasSuffix(file.Name(), ".tar.gz") {
			return errors.New("unexpected backup entry")
		}
	}
	if !remove {
		return nil
	}
	for _, file := range files {
		if e = child.Remove(file.Name()); e != nil {
			return e
		}
	}
	return root.Remove(name)
}
