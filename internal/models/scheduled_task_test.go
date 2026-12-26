package models

import (
	"reflect"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestScheduledTaskDeviceIDsPersistAsJSON(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&ScheduledTask{}); err != nil {
		t.Fatal(err)
	}

	want := []string{"giffgaff", "ctexcel"}
	task := ScheduledTask{ID: "task-1", Name: "multi-sim", DeviceIDs: want}
	if err := db.Create(&task).Error; err != nil {
		t.Fatal(err)
	}

	var got ScheduledTask
	if err := db.First(&got, "id = ?", task.ID).Error; err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.DeviceIDs, want) {
		t.Fatalf("DeviceIDs = %#v, want %#v", got.DeviceIDs, want)
	}
}
