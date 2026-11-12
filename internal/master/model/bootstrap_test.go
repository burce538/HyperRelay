package model

import (
	"path/filepath"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestBootstrapPreservesExistingAdminPassword(t *testing.T) {
	beforeDB := DB
	db, err := InitDB(filepath.Join(t.TempDir(), "bootstrap.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		DB = beforeDB
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	if err := db.AutoMigrate(&User{}); err != nil {
		t.Fatal(err)
	}
	const name = "bootstrap-test-admin"
	if err := bootstrapAdmin(db, name, "", "initial-secret"); err != nil {
		t.Fatal(err)
	}
	var admin User
	if err := db.Where("username = ?", name).First(&admin).Error; err != nil {
		t.Fatal(err)
	}
	initialHash := admin.Password
	if err := bootstrapAdmin(db, name, "", "different-environment-value"); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&admin, admin.ID).Error; err != nil || admin.Password != initialHash {
		t.Fatalf("existing password changed at bootstrap: %v", err)
	}
	if err := bootstrapAdmin(db, name, "explicit-reset", "ignored-initial-password"); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&admin, admin.ID).Error; err != nil {
		t.Fatal(err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(admin.Password), []byte("explicit-reset")); err != nil {
		t.Fatal(err)
	}
}
