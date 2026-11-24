package service

import (
	"context"
	"testing"
	"time"

	sdkservice "github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
)

// Remove 的引用守卫：被存活渠道引用的模板拒绝删除（引用置空会让那些渠道的
// 结算折扣在下一张账静默跳回原价），无引用的正常删除；软删渠道不计数。
func TestTemplateRemoveRefuseReferenced(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Template{}, &models.Channel{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s := Templates{Service: sdkservice.Service{Orm: db}}

	tpl := models.Template{Name: "tpl"}
	if err := db.Create(&tpl).Error; err != nil {
		t.Fatalf("seed template: %v", err)
	}
	referencing := models.Channel{Label: "used", TemplateId: &tpl.Id}
	if err := db.Create(&referencing).Error; err != nil {
		t.Fatalf("seed channel: %v", err)
	}
	softDeleted := models.Channel{Label: "gone", TemplateId: &tpl.Id}
	if err := db.Create(&softDeleted).Error; err != nil {
		t.Fatalf("seed deleted channel: %v", err)
	}
	if err := db.Model(&models.Channel{}).Where("id = ?", softDeleted.Id).
		Update("deleted_at", time.Now().UnixMilli()).Error; err != nil {
		t.Fatalf("soft delete channel: %v", err)
	}

	if err := s.Remove(context.Background(), tpl.Id, 1, "tester"); err == nil {
		t.Fatalf("被引用的模板必须拒绝删除")
	}

	// 引用移走后即可删除
	if err := db.Model(&models.Channel{}).Where("id = ?", referencing.Id).
		Update("template_id", nil).Error; err != nil {
		t.Fatalf("clear reference: %v", err)
	}
	if err := s.Remove(context.Background(), tpl.Id, 1, "tester"); err != nil {
		t.Fatalf("无引用模板应可删除: %v", err)
	}
	// 系统软删约定：行保留，deleted_at 打毫秒标记
	var row models.Template
	if err := db.Unscoped().First(&row, "id = ?", tpl.Id).Error; err != nil {
		t.Fatalf("reload: %v", err)
	}
	if row.DeletedAt == 0 {
		t.Fatalf("模板应已打软删标记")
	}
}
