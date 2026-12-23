package services

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"deploycp/internal/config"
	"deploycp/internal/models"
	"deploycp/internal/repositories"
)

func TestConcurrentInitialAdminCreatesOnlyOneAccount(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "setup.sqlite")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	if err := db.AutoMigrate(&models.User{}); err != nil {
		t.Fatal(err)
	}
	repos := repositories.New(db)
	service := NewAuthService(&config.Config{}, repos.Users, repos.Sessions, nil)
	const attempts = 8
	start := make(chan struct{})
	results := make(chan error, attempts)
	var wg sync.WaitGroup
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results <- service.CreateInitialAdmin("Test Admin", fmt.Sprintf("admin%d@example.com", i), fmt.Sprintf("admin%d", i), "test-password-123")
		}(i)
	}
	close(start)
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("successful initial admins = %d, want 1", success)
	}
	users, err := repos.Users.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 1 || !users[0].IsAdmin {
		t.Fatalf("expected exactly one initial admin, got %d users", len(users))
	}
}
