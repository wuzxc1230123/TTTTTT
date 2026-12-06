package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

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

// validProxyURL：与拨号机制同一规则（http/https/socks5/socks5h），必须有
// host，凭据允许。
func TestValidProxyURL(t *testing.T) {
	for _, s := range []string{
		"socks5://h:1080", "socks5h://h:1080", "socks5://u:p@10.0.0.1:1080",
		"http://h:8080", "https://u:p@h:443",
	} {
		if err := validProxyURL(s); err != nil {
			t.Errorf("%q 应通过: %v", s, err)
		}
	}
	for _, s := range []string{"", "ftp://h:21", "socks5://", "socks5:", "http://", "not a url"} {
		if err := validProxyURL(s); err == nil {
			t.Errorf("%q 应被拒绝", s)
		}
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

// 模板绑定渠道分组（多选）：类型 = 绑定集合的公共类型（须同类型），模型
// 范围按各启用分组逐一校验（交集口径）；集合缺失/悬空/重复拒绝；编辑可
// 增删分组（不再锁定），校验同新建。
// 完整落库要过站点运行时的远端分组校验，这里打到它之前的各道闸——闸的
// 顺序本身就是行为（绑分组 → 范围校验 → 站点）。
func TestTemplateBindGroup(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(sqliteTestDSN(t)), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	// TypeModels 也在列：checkTypeModels 现在无条件读类型停用集（「可选
	// 模型」页只停用不删除），生产库里该表由迁移保证存在
	if err := db.AutoMigrate(&models.Template{}, &models.ChannelGroup{}, &models.Pool{}, &models.TypeModels{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s := Templates{Service: sdkservice.Service{Orm: db}}
	ctx := context.Background()

	// A/A2：类型 1 + 各自模型范围（交集口径用）；B：类型 3 + 空范围（= 不限制）
	a := models.ChannelGroup{Name: "A", ChannelType: 1, Models: "gpt-4o", Enabled: true}
	a2 := models.ChannelGroup{Name: "A2", ChannelType: 1, Models: "gpt-4o,o3", Enabled: true}
	b := models.ChannelGroup{Name: "B", ChannelType: 3, Enabled: true}
	if err := db.Create(&a).Error; err != nil {
		t.Fatalf("seed group A: %v", err)
	}
	if err := db.Create(&a2).Error; err != nil {
		t.Fatalf("seed group A2: %v", err)
	}
	if err := db.Create(&b).Error; err != nil {
		t.Fatalf("seed group B: %v", err)
	}

	// 未选分组 / 悬空分组 / 重复：resolveGroups 的闸先于其余校验
	if _, err := s.Insert(ctx, dto.TemplateControl{Name: "t", PoolId: 7, Models: "m", GroupName: "g"}, 1, "tester"); err == nil || !isValidation(err) || !strings.Contains(err.Error(), "请选择渠道分组") {
		t.Fatalf("缺分组必须被拒: %v", err)
	}
	if _, err := s.Insert(ctx, dto.TemplateControl{Name: "t", GroupIds: []int{999}, PoolId: 7, Models: "m", GroupName: "g"}, 1, "tester"); err == nil || !isValidation(err) || !strings.Contains(err.Error(), "分组不存在") {
		t.Fatalf("悬空分组必须被拒: %v", err)
	}
	if _, err := s.Insert(ctx, dto.TemplateControl{Name: "t", GroupIds: []int{a.Id, a.Id}, PoolId: 7, Models: "m", GroupName: "g"}, 1, "tester"); err == nil || !isValidation(err) || !strings.Contains(err.Error(), "重复") {
		t.Fatalf("重复分组必须被拒: %v", err)
	}

	// 类型随集合派生：绑 A 后模型按 A 的范围校验（表单体已无类型字段），
	// 范围外的模型点名分组页；范围内则继续走到站点校验（无站点行 →「不
	// 存在」，证明绑分组闸已过）
	_, err = s.Insert(ctx, dto.TemplateControl{Name: "t", GroupIds: []int{a.Id}, PoolId: 7, Models: "claude-3", GroupName: "g"}, 1, "tester")
	if err == nil || !isValidation(err) || !strings.Contains(err.Error(), "渠道分组") {
		t.Fatalf("分组范围外模型必须被拒: %v", err)
	}
	_, err = s.Insert(ctx, dto.TemplateControl{Name: "t", GroupIds: []int{a.Id}, PoolId: 7, Models: "gpt-4o", GroupName: "g"}, 1, "tester")
	if err == nil || !strings.Contains(err.Error(), "站点") {
		t.Fatalf("范围内模型应过绑分组闸、走到站点校验: %v", err)
	}

	// 多分组交集口径：o3 在 A2 范围内但不在 A，整单被拒并点名 A；收窄到
	// 交集（gpt-4o）则过闸走到站点
	_, err = s.Insert(ctx, dto.TemplateControl{Name: "t", GroupIds: []int{a.Id, a2.Id}, PoolId: 7, Models: "gpt-4o,o3", GroupName: "g"}, 1, "tester")
	if err == nil || !isValidation(err) || !strings.Contains(err.Error(), "A") {
		t.Fatalf("多绑定下交集外的模型必须被拒并点名分组: %v", err)
	}
	_, err = s.Insert(ctx, dto.TemplateControl{Name: "t", GroupIds: []int{a.Id, a2.Id}, PoolId: 7, Models: "gpt-4o", GroupName: "g"}, 1, "tester")
	if err == nil || !strings.Contains(err.Error(), "站点") {
		t.Fatalf("交集内的模型应过绑定闸、走到站点校验: %v", err)
	}

	// 跨类型集合拒绝：ChannelType 快照单值，绑定的分组须同一供应商类型
	_, err = s.Insert(ctx, dto.TemplateControl{Name: "t", GroupIds: []int{a.Id, b.Id}, PoolId: 7, Models: "gpt-4o", GroupName: "g"}, 1, "tester")
	if err == nil || !isValidation(err) || !strings.Contains(err.Error(), "类型不一致") {
		t.Fatalf("跨类型绑定必须被拒: %v", err)
	}

	// 编辑放开（多选口径）：已绑定行增删分组放行，校验同新建——换到 B
	//（空范围 = 类型白名单放行）走到站点校验；添上跨类型的 B 被拒
	bound := models.Template{Name: "bound", GroupIds: strconv.Itoa(a.Id), ChannelType: 1, PoolId: 7, GroupName: "g", Models: "gpt-4o"}
	if err := db.Create(&bound).Error; err != nil {
		t.Fatalf("seed bound template: %v", err)
	}
	rebind := dto.TemplateUpdateReq{Id: bound.Id, TemplateControl: dto.TemplateControl{
		Name: "bound", GroupIds: []int{b.Id}, PoolId: 7, Models: "gpt-4o", GroupName: "g"}}
	if err := s.Update(ctx, rebind, 1, "tester"); err == nil || strings.Contains(err.Error(), "分组不可修改") {
		t.Fatalf("换绑不应再被锁定闸拦截: %v", err)
	}
	crossType := dto.TemplateUpdateReq{Id: bound.Id, TemplateControl: dto.TemplateControl{
		Name: "bound", GroupIds: []int{b.Id, a.Id}, PoolId: 7, Models: "gpt-4o", GroupName: "g"}}
	if err := s.Update(ctx, crossType, 1, "tester"); err == nil || !isValidation(err) || !strings.Contains(err.Error(), "类型不一致") {
		t.Fatalf("编辑成跨类型集合必须被拒: %v", err)
	}
}

// SetEnabled 的站点闸门（只拦启用方向）：绑定已禁站点（accept_new=false）的
// 模板不能被（重新）启用；停用方向永远放行——那是管理员对受影响模板的处置
// 手段。单测无站点运行时（runtime.Pools 为 nil），连接现状一档自然跳过，
// 落库的 accept_new 闸照拦。
func TestTemplateSetEnabledPoolGate(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(sqliteTestDSN(t)), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Template{}, &models.Pool{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	s := Templates{Service: sdkservice.Service{Orm: db}}
	ctx := context.Background()
	if err := db.Create(&models.Pool{Name: "closed", AcceptNew: false}).Error; err != nil {
		t.Fatalf("seed pool: %v", err)
	}
	var pool models.Pool
	if err := db.First(&pool, "name = ?", "closed").Error; err != nil {
		t.Fatalf("load pool: %v", err)
	}
	tpl := models.Template{Name: "tpl", ChannelType: 1, PoolId: int64(pool.Id), GroupName: "g", Models: "m", Enabled: false}
	if err := db.Create(&tpl).Error; err != nil {
		t.Fatalf("seed template: %v", err)
	}

	// 启用方向：站点已禁 → 拒，模板保持停用
	err = s.SetEnabled(ctx, dto.TemplateStatusReq{Id: tpl.Id, Enabled: true}, 1, "tester")
	if err == nil || !isValidation(err) || !strings.Contains(err.Error(), "停止接收新渠道") {
		t.Fatalf("已禁站点的模板启用必须被拒: %v", err)
	}
	var row models.Template
	if err := db.First(&row, "id = ?", tpl.Id).Error; err != nil {
		t.Fatalf("load template: %v", err)
	}
	if row.Enabled {
		t.Fatal("被拒的启用不得改动模板")
	}

	// 停用方向：放行（已停用的行重复停用仍写库成功）
	if err := s.SetEnabled(ctx, dto.TemplateStatusReq{Id: tpl.Id, Enabled: false}, 1, "tester"); err != nil {
		t.Fatalf("停用方向应放行: %v", err)
	}

	// 启用不存在的模板：404 语义的普通错误
	if err := s.SetEnabled(ctx, dto.TemplateStatusReq{Id: 99999, Enabled: true}, 1, "tester"); err == nil {
		t.Fatal("不存在的模板必须报错")
	}
}
