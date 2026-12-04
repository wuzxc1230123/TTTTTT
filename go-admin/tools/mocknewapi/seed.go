package main

import (
	"database/sql"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	"go.yaml.in/yaml/v3"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/secret"
	common "go-admin/common/models"
)

// seed registers the mock site as a nasub pool (the PAT is sealed with the
// master key's NewAPI subkey — plaintext would be refused at load) and plants
// one 批次 (nasub_supply) with three channels placed on it, two batch bills
// under it (one settled, one open) and the batch's billing watermark parked
// at the open bill's end. The local rows carry NO cached figures: the page's
// 已用 stays zero until the worker's first refresh round pulls used_quota off
// the mock, which is the point — the numbers you see arrive through the real
// sync pipeline (待结 then grows with it: what is used past the watermark
// is the next day's bill).

func seed() {
	var (
		driver = flag.String("driver", "sqlite", "sqlite | mysql（与应用 settings 的 driver 一致）")
		dsn    = flag.String("dsn", "go-admin-db.db", "sqlite 文件路径或 mysql DSN")
		mkey   = flag.String("masterkey", "", "nasub 主键；默认读 NASUB_MASTER_KEY，再读 config/settings.yml 的 extend.nasub.masterkey")
		cfg    = flag.String("config", "config/settings.yml", "主键回读的配置文件")
		base   = flag.String("base-url", "http://"+defaultAddr, "mock 站点地址")
		token  = flag.String("token", defaultToken, "mock 站点的 PAT（须与 serve 的 -token 一致）")
		owner  = flag.Int("owner-id", 1, "批次归属 sys_user id（管理员后台全量可见，通常 1 即可）")
	)
	flag.Parse()

	master, src, err := resolveMasterKey(*mkey, *cfg)
	if err != nil {
		log.Fatalf("master key: %v", err)
	}
	box, err := secret.New(master)
	if err != nil {
		log.Fatalf("master key: %v", err)
	}
	log.Printf("master key resolved from %s", src)

	var orm *gorm.DB
	switch *driver {
	case "sqlite":
		orm, err = gorm.Open(sqlite.Open(*dsn), &gorm.Config{})
	case "mysql":
		orm, err = gorm.Open(gormmysql.Open(*dsn), &gorm.Config{})
	default:
		log.Fatalf("unknown driver %q", *driver)
	}
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	for _, m := range []any{&models.Pool{}, &models.Supply{}, &models.Channel{}, &models.ChannelPlacement{},
		&models.SettleBill{}, &models.Settlement{}} {
		if err := orm.AutoMigrate(m); err != nil {
			log.Fatalf("migrate %T: %v", m, err)
		}
	}

	// 池：按名字幂等（重复 seed 更新同一行）；id 一经确定就不再变——PAT
	// 的密封绑 pool:<id>:pat，换 id 旧密文就打不开了。
	var pool models.Pool
	if err := orm.Where("name = ?", "mock-site").First(&pool).Error; err != nil {
		pool = models.Pool{Model: common.Model{Id: seedPoolID}, Name: "mock-site", BaseUrl: *base,
			Dialect: "newapi", AcceptNew: true, QuotaPerUnit: defaultQPU}
		pool.CreateBy, pool.UpdateBy = *owner, *owner
		if err := orm.Create(&pool).Error; err != nil {
			log.Fatalf("create pool: %v", err)
		}
	} else if err := orm.Model(&pool).Updates(map[string]any{"base_url": *base, "accept_new": true}).Error; err != nil {
		log.Fatalf("update pool: %v", err)
	}
	if err := orm.Model(&pool).Update("pat", box.NewAPI.Seal(fmt.Sprintf("pool:%d:pat", pool.Id), []byte(*token))).Error; err != nil {
		log.Fatalf("seal pat: %v", err)
	}

	// 清掉上一轮的 mock 批次（硬删：软删行会占住已用汇总，结算口径含软删）
	// 及其账单、结账流水；旧口径（渠道粒度）的 mock 账单按渠道名认。
	var olds []models.Supply
	if err := orm.Unscoped().Where("label LIKE ?", seedPrefix+"%").Find(&olds).Error; err != nil {
		log.Fatalf("read old batches: %v", err)
	}
	oldIDs := make([]int, len(olds))
	for i, s := range olds {
		oldIDs[i] = s.Id
	}
	if len(oldIDs) > 0 {
		orm.Unscoped().Where("channel_id IN (SELECT id FROM nasub_channel WHERE supply_id IN ?)", oldIDs).
			Delete(&models.ChannelPlacement{})
		orm.Unscoped().Where("supply_id IN ?", oldIDs).Delete(&models.Channel{})
		orm.Unscoped().Where("id IN ?", oldIDs).Delete(&models.Supply{})
	}
	orm.Unscoped().Where("supply_label LIKE ? OR channel_name LIKE ?", seedPrefix+"%", "mock-ch-%").
		Delete(&models.SettleBill{})
	orm.Unscoped().Where("note = ?", seedNote).Delete(&models.Settlement{})

	// 批次（上传主表）+ 三个子表渠道，投放挂在 mock 池上（created，站点 id
	// 101..103 与 mock 的预置渠道一一对应，remark 同串）。
	now := time.Now().Unix()
	supply := models.Supply{OwnerUserId: *owner, AdminId: *owner, Label: seedPrefix + "批次A",
		Type: 1, Models: "gpt-4o,gpt-4o-mini", Mode: "single", KeyCount: seedCount, Status: 1,
		BilledQuota: 275000, BilledAt: now}
	supply.CreateBy, supply.UpdateBy = *owner, *owner
	if err := orm.Create(&supply).Error; err != nil {
		log.Fatalf("create supply: %v", err)
	}

	ts := time.Now().Format("20060102150405")
	for i := 0; i < seedCount; i++ {
		ch := models.Channel{
			Model:       common.Model{Id: 910001 + i},
			OwnerUserId: *owner, AdminId: *owner, SupplyId: &supply.Id,
			Label: supply.Label, Name: fmt.Sprintf("%s批次A-%s-%02d", seedPrefix, ts, i+1),
			Spec: []byte(`{"mode":"single"}`), WantStatus: 1,
		}
		ch.CreateBy, ch.UpdateBy = *owner, *owner
		if err := orm.Create(&ch).Error; err != nil {
			log.Fatalf("create channel %d: %v", ch.Id, err)
		}
		pl := models.ChannelPlacement{ChannelId: int(ch.Id), PoolId: int64(pool.Id),
			State: models.PlacementCreated, NewapiChannelId: intPtr(seedFirstID + i),
			Remark: fmt.Sprintf("portal:u1:mock%03d", i+1), CreateBy: *owner}
		if err := orm.Create(&pl).Error; err != nil {
			log.Fatalf("create placement %d: %v", ch.Id, err)
		}
	}
	// 批次账单（批次粒度）：前日一条已结（$0.30，期初 0→150000，挂在一条
	// 结账流水上），昨日一条未结（$0.25，150000→275000）。主表的出账水位停在
	// 275000：每日出账（UTC 00:05）只把这之上的增量落成新账单——mock 的消耗
	// 模拟器持续走量，待结（未结账单的应付合计 + 未出账的增量）随之变大。
	utc := time.Now().UTC()
	paid := models.Settlement{UserId: *owner, AmountUsd: 0.30, UsedUsd: 0.30, SettleUsd: 0.30,
		ExchangeRate: 6.7, Note: seedNote}
	paid.CreateBy = *owner
	if err := orm.Create(&paid).Error; err != nil {
		log.Fatalf("create settlement: %v", err)
	}
	settled := models.SettleBill{OwnerUserId: *owner, SupplyId: supply.Id, SupplyLabel: supply.Label, Type: 1,
		BillDate:   utc.AddDate(0, 0, -2).Format("2006-01-02"),
		QuotaStart: 0, QuotaEnd: 150000, WindowEnd: now - 86400, FaceUsd: 0.30, Rate: 1, PayableUsd: 0.30,
		Status: models.BillSettled, SettlementId: paid.Id, SettledAt: &now}
	settled.CreateBy = *owner
	if err := orm.Create(&settled).Error; err != nil {
		log.Fatalf("create settled bill: %v", err)
	}
	open := models.SettleBill{OwnerUserId: *owner, SupplyId: supply.Id, SupplyLabel: supply.Label, Type: 1,
		BillDate:   utc.AddDate(0, 0, -1).Format("2006-01-02"),
		QuotaStart: 150000, QuotaEnd: 275000, WindowEnd: now,
		FaceUsd: 0.25, Rate: 1, PayableUsd: 0.25, Status: models.BillUnsettled}
	open.CreateBy = *owner
	if err := orm.Create(&open).Error; err != nil {
		log.Fatalf("create open bill: %v", err)
	}

	fmt.Printf(`
mock 数据已写入（driver=%s）：
  池   mock-site  id=%d  -> %s  (PAT 已密封)
  批次 MOCK-批次A  id=%d  (3 渠道 910001-910003, 已结 $0.30, 未结 $0.25, 出账水位 275000)
本地快照列为空 —— 重启 go-admin 后 worker 的定期轮会从 mock 站点把
已用额度同步进来（约 1-5 分钟内列表出现数字，之后每分钟随消耗增长）。

启动顺序：
  1) go run ./tools/mocknewapi serve          # mock 站点（127.0.0.1:9911）
  2) 重启 go-admin（池在启动时加载；未启动 mock 也能起，worker 每 30s 重试重连）
  3) 打开 /#/nasub/admin/channels 查看已用/已结/待结
  4) 手动改数：curl -X POST 127.0.0.1:9911/__mock/usage -d '{"id":101,"quota":999999}'
`, *driver, pool.Id, *base, supply.Id)
}

// resolveMasterKey answers the nasub master key: flag, then env, then the
// config file's extend.nasub.masterkey (the app's own order, minus the file).
func resolveMasterKey(flagVal, cfgPath string) (key []byte, src string, err error) {
	if flagVal != "" {
		return []byte(flagVal), "-masterkey flag", nil
	}
	if env := os.Getenv("NASUB_MASTER_KEY"); env != "" {
		return []byte(env), "env NASUB_MASTER_KEY", nil
	}
	raw, rerr := os.ReadFile(cfgPath)
	if rerr != nil {
		return nil, "", fmt.Errorf("no flag/env and cannot read %s: %w", cfgPath, rerr)
	}
	var doc struct {
		Extend struct {
			Nasub struct {
				MasterKey string `yaml:"masterkey"`
			} `yaml:"nasub"`
		} `yaml:"extend"`
	}
	if uerr := yaml.Unmarshal(raw, &doc); uerr != nil {
		return nil, "", fmt.Errorf("parse %s: %w", cfgPath, uerr)
	}
	if strings.TrimSpace(doc.Extend.Nasub.MasterKey) == "" {
		return nil, "", fmt.Errorf("no master key: set NASUB_MASTER_KEY (must be the app's key; <32 bytes is refused)")
	}
	return []byte(doc.Extend.Nasub.MasterKey), cfgPath + " extend.nasub.masterkey", nil
}

func intPtr(i int) *int { return &i }

// seedNote marks the mock settlement row so a re-seed can drop it.
const seedNote = "mocknewapi seed"

var _ = sql.Open // keep database/sql imported for driver documentation parity
