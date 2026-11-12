package model

import (
	"bytes"
	"context"
	"errors"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"strings"
	"testing"
	"time"
)

func TestSecurityDebugSQLDoesNotLogCredentialValues(t *testing.T) {
	var output bytes.Buffer
	log := databaseLogger(true, &output)
	db, e := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: log})
	if e != nil {
		t.Fatal(e)
	}
	sql, _ := db.DB()
	defer sql.Close()
	if e = db.AutoMigrate(&DeviceGroup{}); e != nil {
		t.Fatal(e)
	}
	group := DeviceGroup{Name: "test", Token: "secret-node-credential"}
	if e = db.Create(&group).Error; e != nil {
		t.Fatal(e)
	}
	var row DeviceGroup
	db.Where("token = ?", group.Token).First(&row)
	log.Trace(context.Background(), time.Now(), func() (string, int64) { return "SELECT token FROM device_groups WHERE token = ?", 0 }, errors.New("secret-driver-credential"))
	if strings.Contains(output.String(), group.Token) || strings.Contains(output.String(), "secret-driver-credential") {
		t.Fatal("SQL credentials appeared in debug logs")
	}
	if !strings.Contains(output.String(), "SELECT") {
		t.Fatal("safe query diagnostics missing")
	}
}
