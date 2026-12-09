package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/service/syncinfra"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// 后台舰队的工作租约表上线（nasub_worker_lease）：推送 sweep 与密钥日志
// 同步的单写者栅栏靠它 CAS 抢持有权。此前这张表只在测试里 AutoMigrate，
// migrate 建出来的库里没有它——Lease.Acquire 的自举 FirstOrCreate 直接报
// 表不存在，错误被吞成「租约不在手」，两大 worker 从此每轮整轮静默让路：
// 密钥不推、请求日志不同步，一行日志都没有。补表即修复。幂等：AutoMigrate
// + 两个槽位行按 NOT EXISTS 语义播种（Acquire 的自举也能补，显式播种只是
// 让空表语义完整）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1846000000000NasubWorkerLease)
}

func _1846000000000NasubWorkerLease(db *gorm.DB, version string) error {
	if err := db.AutoMigrate(&syncinfra.WorkerLease{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		slots := []syncinfra.WorkerLease{
			{ID: syncinfra.LeaseSlotPush, HeldUntil: 0, Holder: ""},
			{ID: syncinfra.LeaseSlotKeyLog, HeldUntil: 0, Holder: ""},
		}
		for i := range slots {
			if err := tx.Where("id = ?", slots[i].ID).FirstOrCreate(&slots[i]).Error; err != nil {
				return err
			}
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
