// Package jobs journals controller operations. The caller must own the
// operations lock through completion. Only the authenticated request may
// supply work: the database contains no commands, credentials or payloads.
package jobs

import (
	"context"
	"deploycp/internal/feedback"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"deploycp/internal/models"

	"gorm.io/gorm"
)

type Record struct {
	Code       string `json:"code,omitempty"`
	Reference  string `json:"reference,omitempty"`
	ResourceID uint   `json:"resource_id,omitempty"`
	Detail     string `json:"detail,omitempty"`

	ID        uint      `json:"id"`
	Actor     uint      `json:"actor"`
	Kind      string    `json:"kind"`
	State     string    `json:"state" gorm:"index"`
	Stage     string    `json:"stage"`
	CreatedAt time.Time `json:"created_at" gorm:"index"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (Record) TableName() string { return "operation_jobs" }
func Migrate(db *gorm.DB) error  { return db.AutoMigrate(&Record{}) }

type Scope struct {
	Reference string
	DB        *gorm.DB
	Actor     uint
}
type scopeKey struct{}

var Key scopeKey

type activeKey struct{}
type task struct {
	Scope
	id    uint
	limit time.Duration
	kind  string
}

var unavailable = errors.New("cannot record host operation")
var unconfirmed = errors.New("operation status could not be saved. Check the resource before retrying")

// Recover runs only under the cross-process operations lock. A surviving
// installer can hold the same lock after the controller exits.
func Recover(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// Restores can also leave a safety backup in progress.
		var sites []uint
		if err := tx.Model(&Record{}).Where("state = ? AND resource_id > 0 AND kind IN ?", "running", []string{"site.backup", "site.restore"}).Pluck("resource_id", &sites).Error; err != nil {
			return err
		}
		if len(sites) > 0 {
			if err := tx.Model(&models.PlatformBackup{}).Where("website_id IN ? AND status = ?", sites, "running").Update("status", "interrupted").Error; err != nil {
				return err
			}
		}
		if err := tx.Model(&Record{}).Where("state = ? AND kind = ?", "running", "docker.restore").Updates(map[string]any{
			"state": "interrupted", "code": "INTERRUPTED", "detail": dockerRestoreCheck,
		}).Error; err != nil {
			return err
		}
		return tx.Model(&Record{}).Where("state IN ?", []string{"queued", "running"}).Updates(map[string]any{
			"state": "interrupted", "code": "INTERRUPTED", "detail": "Check the resource and run a repair preview before retrying.",
		}).Error
	})
}

func (s Scope) enqueue(kind string, limit time.Duration) (task, error) {
	if s.DB == nil || s.Actor == 0 || limit <= 0 {
		return task{}, unavailable
	}
	r := Record{Reference: s.Reference, Actor: s.Actor, Kind: kind, State: "queued"}
	if err := s.DB.Create(&r).Error; err != nil {
		return task{}, unavailable
	}
	return task{Scope: s, id: r.ID, limit: limit, kind: kind}, nil
}

// Only these fixed recovery instructions may cross from a failed worker
// into the jobs feed. Never record a wrapped command error or database dump.
type RestoreFailure struct {
	SafetyID   uint
	Incomplete bool
}

func (r RestoreFailure) PublicNotice() feedback.Notice {
	return feedback.Failure("RESTORE_FAILED", r.Error(), "")
}
func (stage DockerSetupFailure) PublicNotice() feedback.Notice {
	return feedback.Failure("DOCKER_SETUP", stage.Error(), "")
}

func (r RestoreFailure) Error() string {
	if r.Incomplete {
		return fmt.Sprintf("Data rollback was incomplete. Keep writes paused and review safety backup #%d.", r.SafetyID)
	}
	return fmt.Sprintf("Previous data from safety backup #%d was reapplied. Verify the site before resuming writes.", r.SafetyID)
}

// DockerSetupFailure uses fixed messages for the installer stages in docker-hosting.sh.
type DockerSetupFailure int

func (stage DockerSetupFailure) Error() string {
	switch stage {
	case 41:
		return "Docker needs a supported Linux host with systemd and cgroup v2. Check for another setup in progress."
	case 42:
		return "Existing Docker or containerd detected. Check Engine 28+, rootless extras, Compose and Buildx before retrying."
	case 43:
		return "Check the distribution package sources, architecture and package manager availability."
	case 44:
		return "Docker repository key verification failed. Check access to download.docker.com and the signing fingerprint."
	case 45:
		return "Check existing Docker repository and key files for conflicts. DeployCP preserves administrator changes."
	case 46:
		return "Check Docker CE package availability, package manager state and system Docker service masks before retrying."
	case 47:
		return "Check the deploycp-docker account and its subordinate UID and GID ranges."
	case 48:
		return "Verify Engine 28+, Compose, Buildx, user namespaces, systemd-logind and user cgroup delegation."
	case 49:
		return "Check the Nginx group, SELinux policy and DeployCP container socket units."
	}
	return "Docker setup could not finish. Check the host service and retry Check installation."
}

const dockerRestoreCheck = "Keep traffic paused. Check Recovery and the safety backup before retrying."

func (t task) transition(from, to string, cause error) error {
	fields := map[string]any{"state": to}
	switch to {
	case "failed":
		fields["code"] = "JOB_FAILED"
		switch t.kind {
		case "docker.restore":
			fields["detail"] = dockerRestoreCheck
		case "site.restore":
			fields["detail"] = "Check the backup, platform state and safety backup before resuming writes."
		case "site.backup":
			fields["detail"] = "Check disk space, file permissions and data connections before retrying."
		case "git.deploy":
			fields["detail"] = "Check repository access, branch and build settings. Verify the active release."
		case "runtime.install":
			fields["detail"] = "Check package sources and installed versions before retrying."
		default:
			fields["detail"] = "Check the last stage and verify the resource before retrying."
		}
		if n, ok := feedback.Known(cause); ok {
			fields["code"] = n.Code
			fields["detail"] = strings.TrimSpace(n.Title + " " + n.Hint)
		}
	case "timeout":
		fields["code"] = "TIMEOUT"
		fields["detail"] = "Timed out. Verify service and operation status before retrying."
	}
	// Preserve recovery instructions even when the original operation timed out.
	if to == "timeout" {
		var recovery RestoreFailure
		if t.kind == "docker.restore" {
			fields["detail"] = dockerRestoreCheck
			if n, ok := feedback.Known(cause); ok && n.Code == "DOCKER_RESTORE_INCOMPLETE" {
				fields["code"], fields["detail"] = n.Code, n.Title+" "+n.Hint
			}
		} else if errors.As(cause, &recovery) {
			fields["code"] = "RESTORE_FAILED"
			fields["detail"] = recovery.Error()
		}
	}
	res := t.DB.Model(&Record{}).Where("id=? AND state=?", t.id, from).Updates(fields)
	if res.Error != nil || res.RowsAffected != 1 {
		return unavailable
	}
	return nil
}

func (t task) execute(parent context.Context, work func(context.Context) error) (err error) {
	if err = t.transition("queued", "running", nil); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithValue(parent, activeKey{}, t), t.limit)
	defer cancel()
	defer func() {
		if recover() != nil {
			err = errors.New("host operation stopped unexpectedly")
		}
		state := "complete"
		if err != nil {
			state = "failed"
		}
		if errors.Is(err, context.DeadlineExceeded) || ctx.Err() == context.DeadlineExceeded {
			state = "timeout"
			if err == nil {
				err = context.DeadlineExceeded
			}
		}
		if e := t.transition("running", state, err); e != nil {
			err = errors.Join(err, unconfirmed)
		}
	}()
	if err = ctx.Err(); err != nil {
		return err
	}
	return work(ctx)
}

// Stage accepts fixed labels only. A nested backup is part of the restore job.
func Stage(ctx context.Context, label string) {
	if t, ok := ctx.Value(activeKey{}).(task); ok {
		t.DB.Model(&Record{}).Where("id=? AND state='running'", t.id).Update("stage", label)
	}
}

// Run keeps synchronous callers' results and the lifetime of request-scoped
// data intact. Maintenance commands without a dashboard scope run directly.
func Run(ctx context.Context, kind string, work func(context.Context) error) error {
	s, ok := ctx.Value(Key).(Scope)
	if !ok || ctx.Value(activeKey{}) != nil {
		return work(ctx)
	}
	t, err := s.enqueue(kind, 65*time.Minute)
	if err != nil {
		return err
	}
	return t.execute(ctx, work)
}

// Resource associates a job with its stable platform ID, without recording
// submitted forms, paths or credentials.
func Resource(ctx context.Context, id uint) {
	if t, ok := ctx.Value(activeKey{}).(task); ok && id != 0 {
		t.DB.Model(&Record{}).Where("id=? AND state='running'", t.id).Update("resource_id", id)
	}
}

var detached sync.WaitGroup

// Drain is called after the HTTP listener and its handlers have stopped.
func Drain(ctx context.Context) error {
	done := make(chan struct{})
	go func() { detached.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Submit detaches work from Fiber. Callers copy all inputs before submission.
// finish owns cleanup even if starting the job fails.
func Submit(ctx context.Context, kind string, work func(context.Context) error, finish func(error)) (uint, error) {
	s, _ := ctx.Value(Key).(Scope)
	t, err := s.enqueue(kind, 65*time.Minute)
	if err != nil {
		finish(err)
		return 0, err
	}
	detached.Add(1)
	go func() { defer detached.Done(); finish(t.execute(context.Background(), work)) }()
	return t.id, nil
}

func Value[T any](ctx context.Context, kind string, work func(context.Context) (T, error)) (T, error) {
	var value T
	err := Run(ctx, kind, func(ctx context.Context) error {
		var e error
		value, e = work(ctx)
		return e
	})
	return value, err
}
