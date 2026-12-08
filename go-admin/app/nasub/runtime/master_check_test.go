package runtime

import (
	"bytes"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/secret"
)

// 主密钥核对（方案决策点 D4）：带着另一把主密钥启动必须失败。此前换钥
// 部署不报错——站点一条条「打不开」，日志里没有一行说得出钥匙换了。

var mcDBRun atomic.Int64

// mcDB 开一张带齐三张表的库；without 在建表时去掉指定的表。
func mcDB(t *testing.T, without ...any) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), mcDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	all := []any{&models.Pool{}, &models.Template{}, &models.MasterCheck{}}
	keep := make([]any, 0, len(all))
	for _, m := range all {
		skip := false
		for _, w := range without {
			// pointers differ per literal: compare the model types
			if fmt.Sprintf("%T", m) == fmt.Sprintf("%T", w) {
				skip = true
			}
		}
		if !skip {
			keep = append(keep, m)
		}
	}
	if err := db.AutoMigrate(keep...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// mcBox 造一把主密钥；same=false 时是另一把。
func mcBox(t *testing.T, same bool) *secret.Box {
	t.Helper()
	fill := byte(0x3c)
	if !same {
		fill = 0x7e
	}
	box, err := secret.New(bytes.Repeat([]byte{fill}, 32))
	if err != nil {
		t.Fatalf("secret.New: %v", err)
	}
	return box
}

func mcRows(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&models.MasterCheck{}).Count(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	return n
}

// seedPool 写一个站点，PAT 用 box 封（与 connection.Seal 同一 AAD）。
func seedPool(t *testing.T, db *gorm.DB, box *secret.Box, id int) {
	t.Helper()
	pool := models.Pool{Name: fmt.Sprintf("pool-%d", id), BaseUrl: fmt.Sprintf("https://site-%d.example", id)}
	if err := db.Create(&pool).Error; err != nil {
		t.Fatalf("create pool: %v", err)
	}
	pool.Pat = box.NewAPI.Seal("pool:"+fmt.Sprint(pool.Id)+":pat", []byte("pat"))
	if err := db.Model(&pool).Update("pat", pool.Pat).Error; err != nil {
		t.Fatalf("seal pat: %v", err)
	}
}

func seedTemplateProxy(t *testing.T, db *gorm.DB, box *secret.Box, name string) {
	t.Helper()
	tp := models.Template{Name: name}
	if err := db.Create(&tp).Error; err != nil {
		t.Fatalf("create template: %v", err)
	}
	tp.ProxySealed = box.ChannelKey.Seal(TemplateProxyField, []byte("socks5://127.0.0.1:1080"))
	if err := db.Model(&tp).Update("proxy_sealed", tp.ProxySealed).Error; err != nil {
		t.Fatalf("seal proxy: %v", err)
	}
}

func TestMasterCheckPassesOnAFreshDatabaseAndRecordsTheCheck(t *testing.T) {
	db := mcDB(t)
	box := mcBox(t, true)
	if err := verifyMasterKey(db, box); err != nil {
		t.Fatalf("fresh database refused: %v", err)
	}
	if got := mcRows(t, db); got != 1 {
		t.Fatalf("check rows = %d, want exactly 1", got)
	}
	// 下一次启动解得开自己写下的校验值
	if err := verifyMasterKey(db, box); err != nil {
		t.Fatalf("second start refused: %v", err)
	}
	if got := mcRows(t, db); got != 1 {
		t.Fatalf("check rows after the second start = %d, want still 1", got)
	}
}

func TestMasterCheckRefusesTheKeyThatSealedNothingAndRecordsNothing(t *testing.T) {
	db := mcDB(t)
	seedPool(t, db, mcBox(t, true), 1)
	other := mcBox(t, false)
	err := verifyMasterKey(db, other)
	if !errors.Is(err, ErrMasterKeyMismatch) {
		t.Fatalf("another master key was accepted: %v", err)
	}
	if got := mcRows(t, db); got != 0 {
		t.Fatalf("a refused key left %d check rows, want 0 -- the next start would trust it", got)
	}
	// 对的那把照常通过，并把校验值记下来
	right := mcBox(t, true)
	if err := verifyMasterKey(db, right); err != nil {
		t.Fatalf("the key that sealed the rows was refused: %v", err)
	}
	if got := mcRows(t, db); got != 1 {
		t.Fatalf("check rows = %d, want 1", got)
	}
	// 此后换一把钥匙，启动在校验值上就失败
	if err := verifyMasterKey(db, other); !errors.Is(err, ErrMasterKeyMismatch) {
		t.Fatalf("another key passed the recorded check: %v", err)
	}
}

func TestMasterCheckCoversTemplateProxiesAlone(t *testing.T) {
	db := mcDB(t)
	seedTemplateProxy(t, db, mcBox(t, true), "tpl")
	if err := verifyMasterKey(db, mcBox(t, false)); !errors.Is(err, ErrMasterKeyMismatch) {
		t.Fatalf("another master key passed with only template proxies sealed: %v", err)
	}
	if err := verifyMasterKey(db, mcBox(t, true)); err != nil {
		t.Fatalf("the sealing key was refused: %v", err)
	}
}

func TestMasterCheckWithoutItsTableStillProbesTheSealedRows(t *testing.T) {
	// 没跑 migrate 的库：没有校验表，核对照做，只是不落校验值
	db := mcDB(t, &models.MasterCheck{})
	seedPool(t, db, mcBox(t, true), 1)
	if err := verifyMasterKey(db, mcBox(t, false)); !errors.Is(err, ErrMasterKeyMismatch) {
		t.Fatalf("another master key passed without the check table: %v", err)
	}
	if err := verifyMasterKey(db, mcBox(t, true)); err != nil {
		t.Fatalf("the sealing key was refused without the check table: %v", err)
	}
	if db.Migrator().HasTable(&models.MasterCheck{}) {
		t.Fatalf("the check must not create its table -- that is migrate's job")
	}
}

func TestMasterCheckIgnoresEmptySealedColumns(t *testing.T) {
	// 建了站点但没填 PAT、模板没配代理：库里没有密文，任何钥匙都先通过
	db := mcDB(t)
	if err := db.Create(&models.Pool{Name: "p", BaseUrl: "https://p.example"}).Error; err != nil {
		t.Fatalf("pool: %v", err)
	}
	if err := db.Create(&models.Template{Name: "t"}).Error; err != nil {
		t.Fatalf("template: %v", err)
	}
	if sealed, opened, err := probeSealed(db, mcBox(t, true)); err != nil || sealed != 0 || opened != 0 {
		t.Fatalf("probe = %d sealed, %d opened, %v; want 0, 0, nil", sealed, opened, err)
	}
	if err := verifyMasterKey(db, mcBox(t, false)); err != nil {
		t.Fatalf("no ciphertext to lose, yet refused: %v", err)
	}
}
