package service

import (
	"context"
	"testing"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/channels"
	"go-admin/app/nasub/service/dto"
)

// 结账日志的数据范围（ListAllSettlements）：供应商为家族口径——本人+名下
// 子供应商的流水，总代可按账号/昵称在家族内过滤；管理员按 data_scope
// （全部/仅名下创建）。登记人（by）只对后台下发，供应商行为空。

func seedSettlementRow(t *testing.T, db *gorm.DB, id, userID int, amount float64) {
	t.Helper()
	// 管理员（user 1）登记：by 列按 create_by 反查 sys_user.username
	row := models.Settlement{UserId: userID, AmountUsd: amount}
	row.SetCreateBy(1)
	row.Id = id
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("seed settlement %d: %v", id, err)
	}
}

func TestListAllSettlementsFamilyScope(t *testing.T) {
	db := familyDB(t)
	seedFamilyUser(t, db, 1, "admin", 0)
	seedFamilyUser(t, db, 10, "master", 1)
	seedFamilyUser(t, db, 11, "sub-of-master", 10)
	seedFamilyUser(t, db, 12, "plain", 1)
	seedFamilyProfile(t, db, 10, 2) // 总代
	seedFamilyProfile(t, db, 11, 3) // 子供应商
	seedFamilyProfile(t, db, 12, 1) // 供应商
	seedSettlementRow(t, db, 1, 10, 100)
	seedSettlementRow(t, db, 2, 11, 50)
	seedSettlementRow(t, db, 3, 12, 20)

	e := &Suppliers{}
	e.Orm = db
	ctx := context.Background()

	page := func(c channels.Caller, q dto.SettlementsAllGetPageReq) []dto.SettlementAllRow {
		t.Helper()
		list := make([]dto.SettlementAllRow, 0)
		if _, err := e.ListAllSettlements(ctx, c, q, &list, new(int64)); err != nil {
			t.Fatalf("ListAllSettlements: %v", err)
		}
		return list
	}
	ids := func(rows []dto.SettlementAllRow) map[int]bool {
		out := map[int]bool{}
		for _, r := range rows {
			out[r.Id] = true
		}
		return out
	}

	// 总代：家族口径（本人+子供应商），看不到别家
	master := channels.Caller{UserID: 10, Supplier: true, FamilyUserIDs: []int64{10, 11}}
	if got := ids(page(master, dto.SettlementsAllGetPageReq{})); !got[1] || !got[2] || got[3] {
		t.Fatalf("master should see family rows 1,2 only, got %v", got)
	}
	// 登记人不下发供应商
	for _, r := range page(master, dto.SettlementsAllGetPageReq{}) {
		if r.By != "" {
			t.Fatalf("supplier rows must not carry `by`, row %d got %q", r.Id, r.By)
		}
	}
	// 家族内按账号过滤（下拉选子供应商）
	if got := ids(page(master, dto.SettlementsAllGetPageReq{Username: "sub-of-master"})); len(got) != 1 || !got[2] {
		t.Fatalf("master filtered by sub account should see row 2 only, got %v", got)
	}

	// 普通供应商：仅本人
	plain := channels.Caller{UserID: 12, Supplier: true, FamilyUserIDs: []int64{12}}
	if got := ids(page(plain, dto.SettlementsAllGetPageReq{})); len(got) != 1 || !got[3] {
		t.Fatalf("plain supplier should see own row 3 only, got %v", got)
	}

	// 管理员 data_scope=1：全部；登记人可见
	admin := channels.Caller{UserID: 1, AllData: true}
	rows := page(admin, dto.SettlementsAllGetPageReq{})
	if got := ids(rows); len(got) != 3 {
		t.Fatalf("all-scope admin should see rows 1,2,3, got %v", got)
	}
	for _, r := range rows {
		if r.By != "admin" {
			t.Fatalf("admin rows carry `by`, row %d got %q", r.Id, r.By)
		}
	}

	// 管理员 data_scope≠1：仅名下创建（三行都建在 admin 名下 = 仍全部可见）
	scoped := channels.Caller{UserID: 1}
	if got := ids(page(scoped, dto.SettlementsAllGetPageReq{})); len(got) != 3 {
		t.Fatalf("scoped creator admin should see the rows they created, got %v", got)
	}
}
