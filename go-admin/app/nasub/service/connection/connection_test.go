package connection

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/secret"
)

var testDBRun atomic.Int64

// 站点凭据的存储红线走一遍真实 sqlite：pat 列落库必须是密文（不含明文
// 用户名/密码）、同一主密钥可解密使用（登录模式识别）、更新留空保持密文、
// 换主密钥后解不开、凭据形态与换址红线照旧拦下。这些行为此前零测试覆盖。

func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	// -count=N 重跑时共享内存库按名字复用会撞上第一遍的数据（站点名/
	// 管理地址都是唯一列）：包级序号让每次开库（含重跑）都拿一份全新库。
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), testDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := db.AutoMigrate(&models.Pool{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func newTestBox(t *testing.T, seed byte) *secret.Box {
	t.Helper()
	master := bytes.Repeat([]byte{seed}, 32)
	box, err := secret.New(master)
	if err != nil {
		t.Fatalf("secret.New: %v", err)
	}
	return box
}

// mergeSave 是测试的便捷封装：Merge 校验 + Save 落库一步到位。
func mergeSave(t *testing.T, db *gorm.DB, box *secret.Box, id int64, in Input) (int64, Merged) {
	t.Helper()
	m, err := Merge(db, box, id, in)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	got, err := Save(context.Background(), db, box, m, 1)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	return got, m
}

// statusErr 断言错误是带 HTTP 状态码的客户端错误。
func statusErr(t *testing.T, err error, wantStatus int) {
	t.Helper()
	if err == nil {
		t.Fatalf("want error with status %d, got nil", wantStatus)
	}
	var ce *Error
	if !errors.As(err, &ce) || ce.Status != wantStatus {
		t.Fatalf("want status %d, got %v", wantStatus, err)
	}
}

func TestPoolCredentialSealedAtRestAndDecryptable(t *testing.T) {
	db := newTestDB(t)
	box := newTestBox(t, 0x2a)

	const user, pass = "admin", "s3cret-pass"
	id, _ := mergeSave(t, db, box, 0, Input{Name: "p1", BaseURL: "https://na.example", PAT: user + ":" + pass})

	var row models.Pool
	if err := db.First(&row, "id = ?", id).Error; err != nil {
		t.Fatalf("reload row: %v", err)
	}
	// 加密存库：pat 列非空，且明文用户名/密码不以任何形式出现在列里。
	//（不能断言密文里没有 ':' 字节：AES 输出是随机的，42 字节里撞出
	// 0x3a 的概率约 15%，那与明文泄漏无关。）
	if len(row.Pat) == 0 {
		t.Fatal("pat 列为空：凭据没有落库")
	}
	if bytes.Contains(row.Pat, []byte(user)) || bytes.Contains(row.Pat, []byte(pass)) {
		t.Fatalf("pat 列疑似明文: %q", row.Pat)
	}

	// 可解密使用：同一主密钥还原 user:password，并识别为登录模式
	cfg, err := Decrypt(box, row)
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if cfg.PAT != user+":"+pass {
		t.Fatalf("解密还原 %q", cfg.PAT)
	}
	if !cfg.LoginMode {
		t.Fatal("user:password 应识别为登录模式")
	}
}

func TestPoolCredentialUndecryptableUnderAnotherMasterKey(t *testing.T) {
	db := newTestDB(t)
	box := newTestBox(t, 0x2a)
	id, _ := mergeSave(t, db, box, 0, Input{Name: "p1", BaseURL: "https://na.example", PAT: "admin:pass"})

	var row models.Pool
	if err := db.First(&row, "id = ?", id).Error; err != nil {
		t.Fatalf("reload row: %v", err)
	}
	// 换了主密钥（模拟泄密场景下的密文被偷）：没有旧密钥就解不开
	other := newTestBox(t, 0x77)
	if _, err := Decrypt(other, row); err == nil {
		t.Fatal("另一把主密钥不应能解密存量密文")
	}
}

func TestPoolUpdateKeepsSealedCredentialWhenPATEmpty(t *testing.T) {
	db := newTestDB(t)
	box := newTestBox(t, 0x2a)
	id, _ := mergeSave(t, db, box, 0, Input{Name: "p1", BaseURL: "https://na.example", PAT: "admin:pass"})

	// 更新（仅改名口径）：PAT 留空 = 保持现有凭据。AES-GCM 每次密封的
	// nonce 不同，重新落库的密文字节必然不同——不变的口径是「明文保持、
	// 列里依旧看不到明文」。
	mergeSave(t, db, box, id, Input{Name: "p1-renamed", BaseURL: "https://na.example", PAT: ""})

	var after models.Pool
	if err := db.First(&after, "id = ?", id).Error; err != nil {
		t.Fatalf("reload row: %v", err)
	}
	if bytes.Contains(after.Pat, []byte("admin")) || bytes.Contains(after.Pat, []byte("pass")) {
		t.Fatalf("留空更新后 pat 列疑似明文: %q", after.Pat)
	}
	cfg, err := Decrypt(box, after)
	if err != nil || cfg.PAT != "admin:pass" {
		t.Fatalf("留空更新后凭据应保持原样可解密: %v %q", err, cfg.PAT)
	}
}

func TestPoolAddressChangeRequiresFreshCredentialAndConfirm(t *testing.T) {
	db := newTestDB(t)
	box := newTestBox(t, 0x2a)
	id, _ := mergeSave(t, db, box, 0, Input{Name: "p1", BaseURL: "https://na.example", PAT: "admin:pass"})

	// 换地址不带新凭据 → 拒（存量密文绝不能带去另一个 new-api）
	_, err := Merge(db, box, id, Input{Name: "p1", BaseURL: "https://other.example", PAT: ""})
	statusErr(t, err, 400)

	// 带新凭据但未确认 → 拒
	_, err = Merge(db, box, id, Input{Name: "p1", BaseURL: "https://other.example", PAT: "admin:pass2"})
	statusErr(t, err, 400)

	// 带新凭据 + 确认 → 通过，落库的是新凭据的密文
	mergeSave(t, db, box, id, Input{Name: "p1", BaseURL: "https://other.example", PAT: "admin:pass2", ConfirmAddressChange: true})
	var row models.Pool
	if err := db.First(&row, "id = ?", id).Error; err != nil {
		t.Fatalf("reload row: %v", err)
	}
	cfg, err := Decrypt(box, row)
	if err != nil || cfg.PAT != "admin:pass2" {
		t.Fatalf("换址后应使用新凭据: %v %q", err, cfg.PAT)
	}
}

func TestPoolCredentialShapeValidation(t *testing.T) {
	db := newTestDB(t)
	box := newTestBox(t, 0x2a)
	id, _ := mergeSave(t, db, box, 0, Input{Name: "p1", BaseURL: "https://na.example", PAT: "admin:pass"})

	for _, pat := range []string{"nocolon", "user:", "user:pa:ss"} {
		_, err := Merge(db, box, id, Input{Name: "p1", BaseURL: "https://na.example", PAT: pat})
		statusErr(t, err, 400)
	}
}

// 换身份时站点行的「记忆」跟着作废：换地址、换登录账号 → login_session 与
// service_identity 清空，下一次开池按新凭据重新登录、重新确认身份——留着
// 就是拿旧账号的会话继续用、拿旧用户名做「我方」归因。同账号只改密码、或
// 只改名 → 保留：会话仍属于这个用户，重新登录只会在站点上多占一个并发
// 会话名额。
func TestPoolReconnectDropsTheOldSessionAndIdentity(t *testing.T) {
	for name, tc := range map[string]struct {
		in        Input
		reconnect bool
	}{
		"rename only":                {Input{Name: "p1-renamed", BaseURL: "https://na.example"}, false},
		"same user, new password":    {Input{Name: "p1", BaseURL: "https://na.example", PAT: "admin:new-pass"}, false},
		"another user":               {Input{Name: "p1", BaseURL: "https://na.example", PAT: "ops:pass"}, true},
		"another address, same user": {Input{Name: "p1", BaseURL: "https://other.example", PAT: "admin:pass", ConfirmAddressChange: true}, true},
	} {
		t.Run(name, func(t *testing.T) {
			db := newTestDB(t)
			box := newTestBox(t, 0x2a)
			id, _ := mergeSave(t, db, box, 0, Input{Name: "p1", BaseURL: "https://na.example", PAT: "admin:pass"})
			// 开池后写回的登录会话与服务身份
			session := box.NewAPI.Seal(fmt.Sprintf("pool:%d:login_session", id), []byte(`{"token":"t"}`))
			if err := db.Model(&models.Pool{}).Where("id = ?", id).
				Updates(map[string]any{"login_session": session, "service_identity": "admin"}).Error; err != nil {
				t.Fatalf("plant the session and identity: %v", err)
			}

			m, err := Merge(db, box, id, tc.in)
			if err != nil {
				t.Fatalf("Merge: %v", err)
			}
			if m.Reconnect != tc.reconnect {
				t.Fatalf("Reconnect = %v; want %v", m.Reconnect, tc.reconnect)
			}
			if _, err := Save(context.Background(), db, box, m, 1); err != nil {
				t.Fatalf("Save: %v", err)
			}
			var row models.Pool
			if err := db.First(&row, "id = ?", id).Error; err != nil {
				t.Fatalf("reload row: %v", err)
			}
			if tc.reconnect {
				if len(row.LoginSession) != 0 || row.ServiceIdentity != "" {
					t.Fatalf("the old identity's session (%d bytes) / identity %q survived the change",
						len(row.LoginSession), row.ServiceIdentity)
				}
				return
			}
			if len(row.LoginSession) == 0 || row.ServiceIdentity != "admin" {
				t.Fatalf("nothing changed identity, yet the session (%d bytes) / identity %q was dropped",
					len(row.LoginSession), row.ServiceIdentity)
			}
		})
	}
}

func TestLoginModePoolIDsClassifiesCredentials(t *testing.T) {
	db := newTestDB(t)
	box := newTestBox(t, 0x2a)

	// 登录凭据站点走正常 Merge/Save；nap_ PAT 是存量直连形态（Merge 现已
	// 拒收新提交），按 seal 的真实口径手工落一行
	loginID, _ := mergeSave(t, db, box, 0, Input{Name: "login-pool", BaseURL: "https://a.example", PAT: "admin:pass"})
	patRow := models.Pool{Name: "pat-pool", BaseUrl: "https://b.example", Dialect: "newapi", AcceptNew: true}
	if err := db.Create(&patRow).Error; err != nil {
		t.Fatalf("seed pat pool: %v", err)
	}
	patSealed := box.NewAPI.Seal(field(int64(patRow.Id), colPAT), []byte("nap_abc123"))
	if err := db.Model(&models.Pool{}).Where("id = ?", patRow.Id).Update("pat", patSealed).Error; err != nil {
		t.Fatalf("seed pat credential: %v", err)
	}

	got := LoginModePoolIDs(context.Background(), db, box)
	if !got[loginID] {
		t.Fatalf("user:password 站点应标记为登录模式: %v", got)
	}
	if got[int64(patRow.Id)] {
		t.Fatalf("nap_ PAT 站点不应标记为登录模式: %v", got)
	}
}
