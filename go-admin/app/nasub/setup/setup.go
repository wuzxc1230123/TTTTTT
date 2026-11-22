// Package setup checks what nasub needs before any of its routes are mounted:
// the master key, the MongoDB connection, and the single-tenant invariant.
//
// Any failure is fatal on purpose (design doc §4.7): a process that comes up
// with these missing has already announced itself as serving, and the failure
// would surface as the first request that touches the module.
package setup

import (
	"os"

	log "github.com/go-admin-team/go-admin-core/v2/logger"
	"github.com/go-admin-team/go-admin-core/v2/sdk/config"

	ext "go-admin/config"
)

// Validate checks extend.nasub and the multi-tenant exclusion. The environment
// variable NASUB_MASTER_KEY wins over the settings file, so the key can stay
// out of the mounted configuration altogether.
func Validate() {
	if _, err := ext.ExtConfig.NaSub.Resolve(); err != nil {
		log.Fatalf("nasub: %v", err)
		os.Exit(1)
	}
	// D17: nasub's pools, push state machine and log syncer are global
	// singletons. Per-host tenant databases would give every tenant a private
	// copy of that state with nothing keeping them apart, so the combination
	// is refused rather than mis-deployed.
	//
	// A single-database setup fills the map with one wildcard entry ("*",
	// core's multiDatabase); a named entry beside or instead of it is a
	// tenant, and that is what this refuses.
	for key := range config.DatabasesConfig {
		if key != "*" {
			log.Fatal("nasub: 检测到多租户数据库配置（settings.database.databases 的 " + key + "）。" +
				"nasub 的号池、推送状态机与日志同步是全局单例，不支持按 Host 分库；" +
				"请移除多租户配置或停用 nasub（设计文档 D17）")
			os.Exit(1)
		}
	}
}
