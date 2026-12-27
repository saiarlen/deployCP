package bootstrap

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"deploycp/internal/config"
	"deploycp/internal/models"
	"deploycp/internal/repositories"
)

func TestV2PooledDatabase(t *testing.T) {
	cfg := &config.Config{}
	cfg.Database.SQLitePath = filepath.Join(t.TempDir(), "private ? data.sqlite")
	db, err := NewDB(cfg)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var conns []*sql.Conn
	defer func() {
		for _, c := range conns {
			c.Close()
		}
	}()
	if pool.Stats().MaxOpenConnections != 4 {
		t.Fatal(pool.Stats())
	}
	for range 4 {
		c, err := pool.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		conns = append(conns, c)
		var syncMode int
		if err := c.QueryRowContext(ctx, "PRAGMA synchronous").Scan(&syncMode); err != nil || syncMode != 2 {
			t.Fatalf("expected FULL durability, got %d: %v", syncMode, err)
		}
		var mode string
		if err := c.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
			t.Fatalf("journal %q %v", mode, err)
		}
		if _, err := c.ExecContext(ctx, "INSERT INTO app_env_vars(go_app_id,key) VALUES(42,'missing')"); err == nil {
			t.Fatal("orphan environment variable accepted")
		}
	}
	if _, err := conns[0].ExecContext(ctx, "BEGIN IMMEDIATE; INSERT INTO platforms(id,name,root_path) VALUES(1,'sample','/site')"); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := conns[1].QueryRowContext(ctx, "SELECT count(*) FROM platforms").Scan(&count); err != nil || count != 0 {
		t.Fatal("uncommitted data visible", count, err)
	}
	if _, err := conns[0].ExecContext(ctx, "COMMIT"); err != nil {
		t.Fatal(err)
	}
	for _, c := range conns {
		c.Close()
	}
	conns = nil
	for _, q := range []string{
		"INSERT INTO users(id,username,email,password_hash) VALUES(1,'test','example@invalid','test')",
		"INSERT INTO user_platform_accesses(user_id,platform_id) VALUES(1,1)",
		"INSERT INTO app_env_vars(go_app_id,key) VALUES(1,'NODE_ENV')",
		"INSERT INTO website_domains(website_id,domain) VALUES(1,'example.test')",
		"DELETE FROM platforms WHERE id=1",
	} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(q, err)
		}
	}
	for _, model := range []any{&models.WebsiteDomain{}, &models.AppEnvVar{}, &models.UserPlatformAccess{}} {
		var n int64
		if err := db.Model(model).Count(&n).Error; err != nil || n != 0 {
			t.Fatalf("orphan %T %d %v", model, n, err)
		}
	}
	now := time.Now().UTC()
	for i, age := range []int{0, 40, 100} {
		at := now.AddDate(0, 0, -age)
		if err := db.Create(&models.ActivityLog{CreatedAt: at}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&models.AuditLog{CreatedAt: at}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&models.AuthSession{SessionID: []string{"a", "b", "c"}[i], UserID: 1, ExpiresAt: at.Add(time.Hour)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := repositories.New(db, "isolated-test-secret").SystemData.PruneHistory(now); err != nil {
		t.Fatal(err)
	}
	for model, want := range map[any]int64{&models.AuditLog{}: 2, &models.ActivityLog{}: 1, &models.AuthSession{}: 1, &models.User{}: 1} {
		var n int64
		if err := db.Model(model).Count(&n).Error; err != nil || n != want {
			t.Fatalf("after pruning %T %d %v", model, n, err)
		}
	}
}
