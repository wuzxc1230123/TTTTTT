package service

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdkservice "github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
)

// sqliteTestDSN 是本包测试的共享内存库 DSN：-count=N 重跑时按名字复用会撞
// 上第一遍的数据（模板名等唯一列），包级序号让每次开库（含重跑）都拿一份
// 全新库。
var sqliteTestDBRun atomic.Int64

func sqliteTestDSN(t *testing.T) string {
	t.Helper()
	return fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), sqliteTestDBRun.Add(1))
}

// validateExtra 镜像 newapi.ParseExtra 的规则：JSON 字段必须是 JSON 对象。
func TestTemplateExtraValidation(t *testing.T) {
	ok := dto.TemplateExtra{ModelMapping: `{"m":"t"}`, ParamOverride: `{"a":1}`}
	if err := validateExtra(ok); err != nil {
		t.Fatalf("合法 extra 被拒: %v", err)
	}
	bad := []dto.TemplateExtra{
		{ModelMapping: `[1,2]`},       // 数组不是对象
		{ParamOverride: "not json"},   // 非 JSON
		{HeaderOverride: `"str"`},     // JSON 字符串不是对象
		{StatusCodeMapping: "12"},     // JSON 数字不是对象
		{Tag: "超过六十四个字符的标签" + string(make([]byte, 64))}, // tag 超长
	}
	for i, x := range bad {
		if err := validateExtra(x); err == nil {
			t.Errorf("case %d 应被拒绝: %+v", i, x)
		}
	}
}

// extraModel：Vertex 区域规范化、auto_ban 布尔转 0/1、字符串裁剪、nil 直通。
func TestTemplateExtraModel(t *testing.T) {
	if got := extraModel(1, nil); got != nil {
		t.Errorf("nil extra: %+v", got)
	}
	v := true
	got := extraModel(41, &dto.TemplateExtra{Other: " us-central1 ", AutoBan: &v,
		ModelMapping: ` {"m":"t"} `, Tag: " vip "})
	if got.Other != `{"default":"us-central1"}` { // 裸区域包成对象
		t.Errorf("vertex other: %q", got.Other)
	}
	if got.ModelMapping != `{"m":"t"}` || got.Tag != "vip" { // 裁剪
		t.Errorf("trim: %+v", got)
	}
	if got.AutoBan == nil || *got.AutoBan != 1 {
		t.Errorf("auto_ban true: %v", got.AutoBan)
	}
	f := false
	if m := extraModel(3, &dto.TemplateExtra{AutoBan: &f}); m.AutoBan == nil || *m.AutoBan != 0 {
		t.Errorf("auto_ban false: %v", m.AutoBan)
	}
	// 非 Vertex 的 other 不动:Azure 的 API 版本原样保留
	if m := extraModel(3, &dto.TemplateExtra{Other: "2025-04-01-preview"}); m.Other != "2025-04-01-preview" {
		t.Errorf("azure other: %q", m.Other)
	}
}

// validProxyURL：只认 socks5/socks5h,必须有 host,凭据允许。
func TestValidProxyURL(t *testing.T) {
	for _, s := range []string{"socks5://h:1080", "socks5h://h:1080", "socks5://u:p@10.0.0.1:1080"} {
		if err := validProxyURL(s); err != nil {
			t.Errorf("%q 应通过: %v", s, err)
		}
	}
	for _, s := range []string{"", "http://h:80", "socks5://", "socks5:", "not a url"} {
		if err := validProxyURL(s); err == nil {
			t.Errorf("%q 应被拒绝", s)
		}
	}
}

// Remove 的引用守卫：被存活渠道引用的模板拒绝删除（引用置空会让那些渠道的
// 结算折扣在下一张账静默跳回原价），无引用的正常删除；软删渠道不计数。
func TestTemplateRemoveRefuseReferenced(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(sqliteTestDSN(t)), &gorm.Config{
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

// 站点钉死（设计 B3 修订）：改模板带不同 pool_id 直接被拒；同 pool_id 的
// 请求越过钉死检查继续常规校验（测试库无站点行，报「所选站点不存在」，
// 恰好证明钉死检查先于业务校验）。
func TestTemplateUpdatePoolImmutable(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(sqliteTestDSN(t)), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Template{}, &models.Channel{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s := Templates{Service: sdkservice.Service{Orm: db}}
	tpl := models.Template{Name: "tpl", ChannelType: 1, PoolId: 7, GroupName: "g", Models: "m"}
	if err := db.Create(&tpl).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	moved := dto.TemplateUpdateReq{Id: tpl.Id, TemplateControl: dto.TemplateControl{PoolId: 8}}
	err = s.Update(context.Background(), moved, 1, "tester")
	if err == nil || !strings.Contains(err.Error(), "站点不可修改") {
		t.Fatalf("换站点必须被拒: %v", err)
	}
	same := dto.TemplateUpdateReq{Id: tpl.Id, TemplateControl: dto.TemplateControl{PoolId: 7}}
	err = s.Update(context.Background(), same, 1, "tester")
	if err == nil || strings.Contains(err.Error(), "站点不可修改") {
		t.Fatalf("同站点不应触发钉死检查: %v", err)
	}
}

// 模板绑定渠道分组：类型 = 所绑分组的类型（派生快照），模型范围按分组
// 校验；绑定缺失/悬空拒绝；已绑定行换绑被拒（存量未绑定行补选放行）。
// 完整落库要过站点运行时的远端分组校验，这里打到它之前的各道闸——闸的
// 顺序本身就是行为（绑分组 → 范围校验 → 站点）。
func TestTemplateBindGroup(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(sqliteTestDSN(t)), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Template{}, &models.ChannelGroup{}, &models.Pool{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s := Templates{Service: sdkservice.Service{Orm: db}}
	ctx := context.Background()

	// A：类型 1 + 模型范围；B：类型 3 + 空范围（= 不限制）
	a := models.ChannelGroup{Name: "A", ChannelType: 1, Models: "gpt-4o", Enabled: true}
	b := models.ChannelGroup{Name: "B", ChannelType: 3, Enabled: true}
	if err := db.Create(&a).Error; err != nil {
		t.Fatalf("seed group A: %v", err)
	}
	if err := db.Create(&b).Error; err != nil {
		t.Fatalf("seed group B: %v", err)
	}

	// 未选分组 / 分组不存在：resolveGroup 的两道闸先于其余校验
	if _, err := s.Insert(ctx, dto.TemplateControl{Name: "t", PoolId: 7, Models: "m", GroupName: "g"}, 1, "tester"); err == nil || !isValidation(err) || !strings.Contains(err.Error(), "请选择渠道分组") {
		t.Fatalf("缺分组必须被拒: %v", err)
	}
	if _, err := s.Insert(ctx, dto.TemplateControl{Name: "t", GroupId: 999, PoolId: 7, Models: "m", GroupName: "g"}, 1, "tester"); err == nil || !isValidation(err) || !strings.Contains(err.Error(), "分组不存在") {
		t.Fatalf("悬空分组必须被拒: %v", err)
	}

	// 类型随分组派生：绑 A 后模型按 A 的范围校验（表单体已无类型字段），
	// 范围外的模型点名分组页；范围内则继续走到站点校验（无站点行 →「不
	// 存在」，证明绑分组闸已过）
	_, err = s.Insert(ctx, dto.TemplateControl{Name: "t", GroupId: a.Id, PoolId: 7, Models: "claude-3", GroupName: "g"}, 1, "tester")
	if err == nil || !isValidation(err) || !strings.Contains(err.Error(), "渠道分组") {
		t.Fatalf("分组范围外模型必须被拒: %v", err)
	}
	_, err = s.Insert(ctx, dto.TemplateControl{Name: "t", GroupId: a.Id, PoolId: 7, Models: "gpt-4o", GroupName: "g"}, 1, "tester")
	if err == nil || !strings.Contains(err.Error(), "站点") {
		t.Fatalf("范围内模型应过绑分组闸、走到站点校验: %v", err)
	}

	// 已绑定行换绑直接被拒（先于 resolveGroup——分组在不在都不放行）
	bound := models.Template{Name: "bound", GroupId: a.Id, ChannelType: 1, PoolId: 7, GroupName: "g", Models: "gpt-4o"}
	if err := db.Create(&bound).Error; err != nil {
		t.Fatalf("seed bound template: %v", err)
	}
	rebind := dto.TemplateUpdateReq{Id: bound.Id, TemplateControl: dto.TemplateControl{
		Name: "bound", GroupId: b.Id, PoolId: 7, Models: "gpt-4o", GroupName: "g"}}
	if err := s.Update(ctx, rebind, 1, "tester"); err == nil || !isValidation(err) || !strings.Contains(err.Error(), "渠道分组不可修改") {
		t.Fatalf("已绑定行换绑必须被拒: %v", err)
	}

	// 同绑定分组：过锁定闸（B 空范围放行一切模型，最后卡在站点不存在）
	sameBind := dto.TemplateUpdateReq{Id: bound.Id, TemplateControl: dto.TemplateControl{
		Name: "bound", GroupId: a.Id, PoolId: 7, Models: "gpt-4o", GroupName: "g"}}
	if err := s.Update(ctx, sameBind, 1, "tester"); err == nil || strings.Contains(err.Error(), "不可修改") {
		t.Fatalf("保持原绑定不应触发锁定闸: %v", err)
	}

	// 存量未绑定行（group_id = 0）编辑时补选一次：锁定闸放行
	legacy := models.Template{Name: "legacy", GroupId: 0, ChannelType: 1, PoolId: 7, GroupName: "g", Models: "gpt-4o"}
	if err := db.Create(&legacy).Error; err != nil {
		t.Fatalf("seed legacy template: %v", err)
	}
	pick := dto.TemplateUpdateReq{Id: legacy.Id, TemplateControl: dto.TemplateControl{
		Name: "legacy", GroupId: a.Id, PoolId: 7, Models: "gpt-4o", GroupName: "g"}}
	if err := s.Update(ctx, pick, 1, "tester"); err == nil || strings.Contains(err.Error(), "不可修改") || strings.Contains(err.Error(), "分组") {
		t.Fatalf("未绑定行补选分组应放行到站点校验: %v", err)
	}
}
