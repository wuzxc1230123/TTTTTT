// Package runtime is the module's process-wide state: 数据库句柄与主密钥盒
// 之外，还有上传密钥推送用的 Asynq 队列——懒加载，不设启动前置。
package runtime

import (
	"context"
	"os"
	"sync"
	"time"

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
	queueMu            sync.Mutex
	queue              *syncinfra.Queue
	queueErr           error
	queueRetryAt       time.Time
	queueWarned        bool
	queueNotice        sync.Once
	queueRetryInterval = 30 * time.Second
)

// Queue answers the key-push kick queue from extend.nasub.redis. A failed
// connection is retried after a short cooldown; nil means Redis is not
// configured or is currently unavailable, so database sweep remains the
// delivery guarantee while kicks recover.
func Queue() *syncinfra.Queue {
	cfg := ext.ExtConfig.Nasub.Redis
	if cfg.Addr == "" {
		queueNotice.Do(func() {
			log.Info("nasub: 未配置 extend.nasub.redis，推送走数据库对账 sweep")
		})
		return nil
	}
	queueMu.Lock()
	defer queueMu.Unlock()
	if queue != nil {
		return queue
	}
	now := time.Now()
	if now.Before(queueRetryAt) {
		return nil
	}
	q, err := syncinfra.OpenQueue(context.Background(), syncinfra.RedisConfig{
		Addr: cfg.Addr, Password: cfg.Password, DB: cfg.DB,
	})
	if err != nil {
		queueErr = err
		queueRetryAt = now.Add(queueRetryInterval)
		if !queueWarned {
			log.Warnf("nasub: Redis 推送队列不可用，推送走数据库对账 sweep，30 秒后重试：%v", err)
			queueWarned = true
		}
		return nil
	}
	recovered := queueWarned || queueErr != nil
	queue, queueErr, queueRetryAt = q, nil, time.Time{}
	if recovered {
		log.Info("nasub: Redis 推送队列已恢复")
	}
	return queue
}

// CloseQueue releases the optional Redis queue after request and worker
// producers have stopped during graceful shutdown.
func CloseQueue() error {
	queueMu.Lock()
	q := queue
	queue = nil
	queueMu.Unlock()
	return q.Close()
}
