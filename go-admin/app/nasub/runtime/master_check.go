package runtime

import (
	"errors"
	"fmt"
	"log"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/secret"
)

// ErrMasterKeyMismatch：进程手里的主密钥，不是封存库内凭据的那一把。
// 启动到此为止——带着错的钥匙跑下去，站点 PAT 与模板代理凭据一条也解不开。
var ErrMasterKeyMismatch = errors.New(
	"主密钥与库内已封存的凭据不匹配：请把 NASUB_MASTER_KEY 恢复成封存这些凭据时使用的那一把")

// masterCheckField 是校验值的 AAD 字段名。站点用 pool:<id>:<列>，撞不上。
const masterCheckField = "master-check"

// masterCheckPlain 是被封住的那句固定话：内容不要紧，要紧的是只有同一把
// 主密钥解得开。
const masterCheckPlain = "nasub master key check"

// TemplateProxyField 是模板出口代理密文的 AAD 字段名，与 channels.ProxyField
// 同值——runtime 不能 import channels（它反过来用 runtime），两者相等由
// channels 包的测试钉住。
const TemplateProxyField = "template:proxy"

// verifyMasterKey 在打开站点之前核对主密钥（方案决策点 D4）。
//
// 库里存着一句用主密钥封住的固定话（nasub_master_check，单行）：解得开，
// 密钥没换；解不开就拒绝启动。
//
// 校验值还不存在时（本功能上线后的第一次启动，或全新安装），先拿库里已有的
// 密文试解，一条都解不开照样拒绝、也不写校验值——否则「先换钥、后升级」的
// 部署会把错的钥匙记成对的。校验表本身还不存在（没跑 migrate）时同样只试解。
func verifyMasterKey(orm *gorm.DB, box *secret.Box) error {
	if orm.Migrator().HasTable(&models.MasterCheck{}) {
		var rows []models.MasterCheck
		if err := orm.Limit(1).Find(&rows).Error; err != nil {
			return fmt.Errorf("读取主密钥校验值: %w", err)
		}
		if len(rows) > 0 {
			if _, oerr := box.NewAPI.Open(masterCheckField, rows[0].Sealed); oerr != nil {
				return ErrMasterKeyMismatch
			}
			return nil
		}
	} else {
		log.Print("nasub: 主密钥校验表不存在（尚未执行 migrate），本次只按库内已有的密文核对")
	}

	// 没有校验值可解：按库内已有的密文核对
	sealed, opened, err := probeSealed(orm, box)
	if err != nil {
		return err
	}
	if sealed > 0 && opened == 0 {
		return ErrMasterKeyMismatch
	}
	if !orm.Migrator().HasTable(&models.MasterCheck{}) {
		return nil
	}
	check := models.MasterCheck{ID: 1, Sealed: box.NewAPI.Seal(masterCheckField, []byte(masterCheckPlain))}
	if err := orm.Create(&check).Error; err != nil {
		return fmt.Errorf("写入主密钥校验值: %w", err)
	}
	log.Printf("nasub: 主密钥核对通过（库内 %d 条已封存凭据，%d 条可解），已写入校验值", sealed, opened)
	return nil
}

// probeSealed 数库里的密文并逐条试解：站点 PAT（NewAPI 子密钥）与模板出口
// 代理（ChannelKey 子密钥）——库里全部密文就这两种。渠道上的代理密文是模板
// 那份的原样快照，不必再数一遍。
func probeSealed(orm *gorm.DB, box *secret.Box) (sealed, opened int, err error) {
	if orm.Migrator().HasTable(&models.Pool{}) {
		var pools []models.Pool
		if err = orm.Select("id", "pat").Find(&pools).Error; err != nil {
			return 0, 0, fmt.Errorf("读取站点凭据: %w", err)
		}
		for _, p := range pools {
			if len(p.Pat) == 0 {
				continue
			}
			sealed++
			if _, derr := connection.Decrypt(box, p); derr == nil {
				opened++
			}
		}
	}
	if orm.Migrator().HasTable(&models.Template{}) {
		var templates []models.Template
		if err = orm.Select("id", "proxy_sealed").Find(&templates).Error; err != nil {
			return 0, 0, fmt.Errorf("读取模板代理凭据: %w", err)
		}
		for _, tp := range templates {
			if len(tp.ProxySealed) == 0 {
				continue
			}
			sealed++
			if _, derr := box.ChannelKey.Open(TemplateProxyField, tp.ProxySealed); derr == nil {
				opened++
			}
		}
	}
	return sealed, opened, nil
}
