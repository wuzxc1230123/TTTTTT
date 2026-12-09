// Package runtime is the module's process-wide state: 数据库句柄与主密钥盒
// 之外，还有上传密钥推送用的 Asynq 队列——懒加载，不设启动前置。
package runtime

import (
	"context"
	"os"
	"sync"

	log "github.com/go-admin-team/go-admin-core/v2/logger"

	"github.com/go-admin-team/go-admin-core/v2/sdk"
	"gorm.io/gorm"

	ext "go-admin/config"

	"go-admin/app/nasub/service/secret"
	"go-admin/app/nasub/service/syncinfra"
)

// MasterKeyEnv 是站点凭据主密钥的环境变量名：值 ≥32 字节。配置缺失不阻断
// 启动——播报与模型配置用不到它；第一次站点凭据操作会拿到固定业务文案
// （errMasterKeyMissing，service/errcode.go 有同文案的稳定码）。
const MasterKeyEnv = "NASUB_MASTER_KEY"

// Orm is the default database, the only one under D17's single-tenant rule.
func Orm() *gorm.DB { return sdk.Runtime.GetDbByTenant("*") }

var (
	boxOnce sync.Once
	box     *secret.Key
	boxErr  error
)

// MasterBox answers the master-key subkey, deriving it on first use and
// caching for the process lifetime（连同错误一起缓存：env 不随进程变）。
func MasterBox() (*secret.Key, error) {
	boxOnce.Do(func() {
		master := os.Getenv(MasterKeyEnv)
		if len(master) < 32 {
			if master == "" {
				log.Warnf("nasub: 环境变量 %s 未配置（≥32 字节），站点凭据无法加密——站点管理不可用", MasterKeyEnv)
			} else {
				log.Warnf("nasub: 环境变量 %s 不足 32 字节，站点凭据无法加密——站点管理不可用", MasterKeyEnv)
			}
			boxErr = errMasterKeyMissing
			return
		}
		box, boxErr = secret.New([]byte(master))
	})
	return box, boxErr
}

type masterKeyError struct{}

func (masterKeyError) Error() string {
	return "主密钥未配置，无法保存凭据（配置 NASUB_MASTER_KEY）"
}

var errMasterKeyMissing error = masterKeyError{}

var (
	queueOnce   sync.Once
	queue       *syncinfra.Queue
	queueErr    error
	queueNotice sync.Once
)

// Queue answers the key-push kick queue, opening it once from
// extend.nasub.redis（连同错误一起缓存：配置不随进程变）。nil = 未配置
// Redis（addr 空）或连不上——推送退回 sweep 对账节拍，最终一致不受影响；
// 首次取用时把结论说一声，之后不再刷屏。
func Queue() *syncinfra.Queue {
	queueOnce.Do(func() {
		cfg := ext.ExtConfig.Nasub
		if cfg.Redis.Addr == "" {
			queueNotice.Do(func() {
				log.Info("nasub: 未配置 extend.nasub.redis，推送走数据库对账 sweep")
			})
			return
		}
		q, err := syncinfra.OpenQueue(context.Background(), syncinfra.RedisConfig{
			Addr: cfg.Redis.Addr, Password: cfg.Redis.Password, DB: cfg.Redis.DB,
		})
		if err != nil {
			queueErr = err
			return
		}
		queue = q
	})
	if queueErr != nil {
		queueNotice.Do(func() {
			log.Warnf("nasub: Redis 推送队列不可用，推送走数据库对账 sweep：%v", queueErr)
		})
	}
	return queue
}
