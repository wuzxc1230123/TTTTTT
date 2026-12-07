package database

import (
	"time"

	mycasbin "github.com/go-admin-team/go-admin-core/v2/casbin"
	log "github.com/go-admin-team/go-admin-core/v2/logger"
	"github.com/go-admin-team/go-admin-core/v2/sdk"
	toolsConfig "github.com/go-admin-team/go-admin-core/v2/sdk/config"
	"github.com/go-admin-team/go-admin-core/v2/sdk/pkg"
	toolsDB "github.com/go-admin-team/go-admin-core/v2/tools/database"
	. "github.com/go-admin-team/go-admin-core/v2/tools/gorm/gormlog"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"gorm.io/gorm/schema"

	"go-admin/common/global"
)

// Setup 配置数据库
func Setup() {
	for k := range toolsConfig.DatabasesConfig {
		setupSimpleDatabase(k, toolsConfig.DatabasesConfig[k])
	}
}

func setupSimpleDatabase(host string, c *toolsConfig.Database) {
	if global.Driver == "" {
		global.Driver = c.Driver
	}
	log.Infof("%s => %s", host, pkg.Green(redactDSN(c.Source)))
	registers := make([]toolsDB.ResolverConfigure, len(c.Registers))
	for i := range c.Registers {
		registers[i] = toolsDB.NewResolverConfigure(
			c.Registers[i].Sources,
			c.Registers[i].Replicas,
			c.Registers[i].Policy,
			c.Registers[i].Tables)
	}
	open, err := openerFor(c.Driver)
	if err != nil {
		log.Fatal(pkg.Red(err.Error()))
	}
	open = withSqliteDefaults(c.Driver, open)

	resolverConfig := toolsDB.NewConfigure(c.Source, c.MaxIdleConns, c.MaxOpenConns, c.ConnMaxIdleTime, c.ConnMaxLifeTime, registers)
	db, err := resolverConfig.Init(&gorm.Config{
		NamingStrategy: schema.NamingStrategy{
			SingularTable: true,
		},
		// PrepareStmt: 每条 SQL 预编译一次并按语句文本缓存,热路径的列表/详情
		// 查询省掉每次的 parse/prepare 往返。迁移命令(cmd/migrate)同样走本
		// Setup,但它是一次性短进程、每条语句至多执行一次,DDL 撞上缓存
		// "需重新准备"的窗口极小(MySQL 8 默认配置下会自动 re-prepare)。
		// 若将来把迁移改成常驻进程内的热路径,再为它单独开
		// Session{PrepareStmt:false}。
		PrepareStmt: true,
		Logger: New(
			logger.Config{
				SlowThreshold: time.Second,
				Colorful:      true,
				LogLevel: logger.LogLevel(
					log.DefaultLogger.Options().Level.LevelForGorm()),
			},
		),
	}, open)

	if err != nil {
		log.Fatal(pkg.Red(c.Driver+" connect error :"), err)
	} else {
		log.Info(pkg.Green(c.Driver + " connect success !"))
	}

	// Keyed by host, matching the database this enforcer reads from. Passing
	// the same key for every host would hand each one the enforcer built from
	// whichever database was configured first, and the rest would be decided
	// by a casbin_rule table that is not theirs.
	e := mycasbin.Setup(db, host)

	sdk.Runtime.SetDbByTenant(host, db)
	sdk.Runtime.SetCasbinByTenant(host, e)
}
