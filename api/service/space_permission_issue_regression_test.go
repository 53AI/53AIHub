package service

import (
	"github.com/53AI/53AIHub/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"testing"
)

func TestSpacePermissionSubjectsRemainTenantScoped(t *testing.T) {
	previous := model.DB
	db, err := gorm.Open(sqlite.Open("file:issue130permissions?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	model.DB = db
	t.Cleanup(func() {
		model.DB = previous
		sqlDB, e := db.DB()
		if e == nil {
			_ = sqlDB.Close()
		}
	})
	if err := db.AutoMigrate(&model.User{}, &model.Permission{}); err != nil {
		t.Fatal(err)
	}
	u := model.User{UserID: 42, Eid: 1, Type: model.UserTypeRegistered, GroupId: 7}
	if err := db.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	foreign := model.Permission{Eid: 2, ResourceType: model.RESOURCE_TYPE_SPACE, ResourceID: 99, SubjectType: model.SUBJECT_TYPE_GROUP, SubjectID: 7, Permission: model.PERMISSION_MANAGE}
	if err := db.Create(&foreign).Error; err != nil {
		t.Fatal(err)
	}
	svc := NewSpacePermissionService(1)
	allowed, err := svc.IsSpaceAdmin(42, 99)
	if err != nil || allowed {
		t.Fatalf("foreign permission leaked: allowed=%v err=%v", allowed, err)
	}
	own := model.Permission{Eid: 1, ResourceType: model.RESOURCE_TYPE_SPACE, ResourceID: 99, SubjectType: model.SUBJECT_TYPE_GROUP, SubjectID: 7, Permission: model.PERMISSION_MANAGE}
	if err := db.Create(&own).Error; err != nil {
		t.Fatal(err)
	}
	allowed, err = svc.IsSpaceAdmin(42, 99)
	if err != nil || !allowed {
		t.Fatalf("own permission missing: allowed=%v err=%v", allowed, err)
	}
}
