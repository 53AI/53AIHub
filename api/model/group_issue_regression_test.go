package model

import (
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"testing"
)

func TestBatchSubmitGroupsRejectsForeignID(t *testing.T) {
	previous := DB
	db, err := gorm.Open(sqlite.Open("file:issue133groups?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	DB = db
	t.Cleanup(func() {
		DB = previous
		sqlDB, e := db.DB()
		if e == nil {
			_ = sqlDB.Close()
		}
	})
	if err := db.AutoMigrate(&Group{}); err != nil {
		t.Fatal(err)
	}
	own := Group{Eid: 1, GroupType: 2, GroupName: "own"}
	foreign := Group{Eid: 2, GroupType: 2, GroupName: "foreign"}
	if err := db.Create(&own).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&foreign).Error; err != nil {
		t.Fatal(err)
	}
	forged := Group{GroupId: foreign.GroupId, Eid: 1, GroupType: 2, GroupName: "changed"}
	if err := BatchSubmitGroups(2, 1, []Group{forged}); err == nil {
		t.Fatal("foreign ID accepted")
	}
	var got Group
	if err := db.First(&got, foreign.GroupId).Error; err != nil {
		t.Fatal(err)
	}
	if got.Eid != 2 || got.GroupName != "foreign" {
		t.Fatalf("foreign group changed: %+v", got)
	}
	got = Group{}
	if err := db.First(&got, own.GroupId).Error; err != nil {
		t.Fatal("own group deleted on rejected batch", err)
	}
}
