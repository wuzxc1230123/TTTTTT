package version

import (
	"runtime"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/cmd/migrate/migration"
	common "go-admin/common/models"
)

// nasub_worker_lease —— 单写者的 DB 侧 fencing 租约（一行，id=1）：advisory
// lock 选举写者，这行租约证明选举仍然成立。写者在每次改状态写之前原子续约，
// 续不过 = 已被顶替，写入放弃。这里建表并播种 id=1 的行，收尾写完成记录
// （运行器不替迁移记，漏写即每次启动重跑）。
func init() {
	_, fileName, _, _ := runtime.Caller(0)
	migration.Migrate.SetVersion(migration.GetFilename(fileName), _1805100000000NasubWorkerLease)
}

func _1805100000000NasubWorkerLease(db *gorm.DB, version string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(&models.WorkerLease{}); err != nil {
			return err
		}
		if err := tx.Where(&models.WorkerLease{ID: 1}).
			FirstOrCreate(&models.WorkerLease{ID: 1}).Error; err != nil {
			return err
		}
		return tx.Create(&common.Migration{Version: version}).Error
	})
}
