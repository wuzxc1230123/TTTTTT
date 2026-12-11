package service

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
	"go-admin/app/nasub/service/newapi"
	"go-admin/app/nasub/service/platform"
	"go-admin/app/nasub/service/secret"
)

// 提交级渠道测试：页面上「测试连接」不再弹逐模型清单，点按钮后台直接对
// 站点跑一次渠道测试，跑完前端提示成功/失败。单次调用最坏 120s（newapi
// 的 testTimeout），同步请求会让按钮干等到超时——照站点探针的两段式：
// start 立即回任务号，测试在后台 goroutine 里跑，status 轮询渐进拿结论。

// keyTestScopePortal / keyTestScopeAdmin 是任务的可见域标记：start 时各
// 自按家族口径/全库挑行，status 校验任务号归属（跨域任务号不可窥探）。
const (
	keyTestScopePortal = "portal"
	keyTestScopeAdmin  = "admin"

	// keyTestJobTTL 是已完成任务的保留窗（前端轮询期的 1 小时远够用），
	// 到期的尸体在下次 start 时顺带清——任务不落库，进程内短生命周期。
	keyTestJobTTL = time.Hour
)

// keyTestJob 是一轮在途测试：单渠道单调用，结论由测试 goroutine 一次性
// 写入（mu 护快照），轮询端拿到 done 前只有骨架（Target 随骨架即给，弹
// 窗先亮目标再等结论）。
type keyTestJob struct {
	mu       sync.Mutex
	scope    string
	submitId string
	testId   string
	target   string
	done     bool
	ok       bool
	msg      string
	seconds  float64
	started  time.Time
}

func (j *keyTestJob) snapshot() (target string, done, ok bool, msg string, secs float64) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.target, j.done, j.ok, j.msg, j.seconds
}

func (j *keyTestJob) finish(ok bool, msg string, secs float64) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.done, j.ok, j.msg, j.seconds = true, ok, msg, secs
}

// keyTestJobs 是进程内任务注册表（与站点探测的 probeJobs 同款）：不落库，
// TTL 到期即清。
var keyTestJobs = struct {
	mu sync.Mutex
	m  map[string]*keyTestJob
}{m: map[string]*keyTestJob{}}

// PortalStartSubmitTest 工作台「测试连接」：家族口径（提交须属 caller 家
// 族），跨家族与不存在同一口径「提交不存在」。
func (e *Keys) PortalStartSubmitTest(ctx context.Context, callerId int, submitId string) (*dto.SubmitTestReport, error) {
	return e.startSubmitTest(ctx, keyTestScopePortal, callerId, submitId)
}

// AdminStartSubmitTest 后台「密钥管理」：同核心，无可见域过滤（路由层
// SupplierGuard 挡供应商）。
func (e *Keys) AdminStartSubmitTest(ctx context.Context, submitId string) (*dto.SubmitTestReport, error) {
	return e.startSubmitTest(ctx, keyTestScopeAdmin, 0, submitId)
}

// PortalSubmitTestStatus / AdminSubmitTestStatus 轮询一轮测试的当前快照。
func (e *Keys) PortalSubmitTestStatus(ctx context.Context, submitId, testId string) (*dto.SubmitTestReport, error) {
	return e.submitTestStatus(ctx, keyTestScopePortal, submitId, testId)
}

func (e *Keys) AdminSubmitTestStatus(ctx context.Context, submitId, testId string) (*dto.SubmitTestReport, error) {
	return e.submitTestStatus(ctx, keyTestScopeAdmin, submitId, testId)
}

// startSubmitTest 校验并启动一轮测试：先挑行（可见域在这里把关——外人连
// 在途任务都复用不到），再建客户端（凭据坏掉立即报，不让任务空转）；同
// scope+提交的在途任务直接复用其任务号（双击/翻页回来再点不叠加真实调
// 用）；测试脱离请求生命周期在 goroutine 里跑。
func (e *Keys) startSubmitTest(ctx context.Context, scope string, callerId int, submitId string) (*dto.SubmitTestReport, error) {
	row, err := e.pickSubmitTestRow(ctx, scope, callerId, submitId)
	if err != nil {
		return nil, err
	}
	client, box, err := e.clientForTestRow(ctx, row.SiteId)
	if err != nil {
		return nil, err
	}
	// 测试目标展示名：站点名 + 脱敏钥（同提交多行可能落在同站，补钥分辨）
	target := row.SiteName
	if masked := maskSecret(box, row.KeySealed); masked != "" {
		target = fmt.Sprintf("%s（%s）", row.SiteName, masked)
	}

	keyTestJobs.mu.Lock()
	// 顺带清 TTL 尸体（与站点探针同款）
	for id, job := range keyTestJobs.m {
		if job.done && time.Since(job.started) > keyTestJobTTL {
			delete(keyTestJobs.m, id)
		}
	}
	for id, job := range keyTestJobs.m {
		if !job.done && job.scope == scope && job.submitId == submitId {
			keyTestJobs.mu.Unlock()
			return &dto.SubmitTestReport{TestId: id, SubmitId: submitId, Target: target}, nil
		}
	}
	keyTestJobs.mu.Unlock()

	testId := fmt.Sprintf("%s-%s-%d", scope, submitId, time.Now().UnixNano())
	job := &keyTestJob{scope: scope, submitId: submitId, testId: testId, target: target, started: time.Now()}
	keyTestJobs.mu.Lock()
	keyTestJobs.m[testId] = job
	keyTestJobs.mu.Unlock()

	// 请求一返回 goroutine 继续跑（时长上界由 TestChannel 自己的 120s 封顶）
	go func() {
		bg := context.Background()
		// 行级测试与单行端点同口径：测前重置状态回读，让回读轮照常跟进
		if err := resetReadbackForRows(e.Orm.WithContext(bg), []int{row.Id}, time.Now().Unix()); err != nil {
			e.Log.Errorf("nasub submit test readback reset: %s", err)
		}
		ok, msg, secs, err := client.TestChannel(bg, *row.NewapiChannelId, newapi.TestOptions{})
		if err != nil {
			ok, msg, secs = false, MaskClientErr(err), 0
		}
		job.finish(ok, msg, secs)
		e.Log.Infof("nasub submit test %s: channel row %d ok=%v msg=%s", testId, row.Id, ok, msg)
	}()
	return &dto.SubmitTestReport{TestId: testId, SubmitId: submitId, Target: target}, nil
}

// submitTestStatus 轮询快照：任务不存在/过期/提交或可见域不符，同一口径
// 「任务不存在」（任务号含纳秒时间戳，猜不出来也不给试探空间）。
func (e *Keys) submitTestStatus(_ context.Context, scope, submitId, testId string) (*dto.SubmitTestReport, error) {
	keyTestJobs.mu.Lock()
	job, ok := keyTestJobs.m[testId]
	keyTestJobs.mu.Unlock()
	if !ok || job.scope != scope || job.submitId != submitId {
		return nil, verrf("测试任务不存在或已过期，请重新发起")
	}
	target, done, ok, msg, secs := job.snapshot()
	return &dto.SubmitTestReport{TestId: testId, SubmitId: submitId, Target: target,
		Done: done, Ok: ok, Msg: msg, Seconds: secs}, nil
}

// keyTestPick 是挑中的一行建成渠道（测试目标）。
type keyTestPick struct {
	Id              int
	SiteId          int
	NewapiChannelId *int
	Models          string
	SiteName        string
	KeySealed       []byte
}

// pickSubmitTestRow 挑测试目标：该提交下已建成、未废弃的渠道行里，取冻
// 结模型名单最多的那一个（并列取 id 小）——最丰富的一行最有代表性；只测
// 一个渠道，不多打真实调用。
func (e *Keys) pickSubmitTestRow(ctx context.Context, scope string, callerId int, submitId string) (*keyTestPick, error) {
	q := e.Orm.WithContext(ctx).
		Table("nasub_supply_key_channel AS c").
		Joins("JOIN nasub_supply_key AS k ON k.id = c.supply_key_id").
		Joins("JOIN nasub_site AS s ON s.id = c.site_id").
		Where("k.submit_id = ?", submitId).
		Where("c.state = ? AND c.newapi_channel_id IS NOT NULL AND c.abandoned = ?",
			models.SupplyKeyChannelCreated, false)
	if scope == keyTestScopePortal {
		// 家族口径（与工作台渠道明细同款）：提交须属 caller 家族
		q = q.Where("k.owner_user_id IN ?", e.ownerScope(ctx, callerId))
	}
	var rows []keyTestPick
	if err := q.Select("c.id, c.site_id, c.newapi_channel_id, c.models, s.name AS site_name, k.key_sealed").
		Order("c.id ASC").Scan(&rows).Error; err != nil {
		e.Log.Errorf("nasub submit test pick: %s", err)
		return nil, err
	}
	if len(rows) == 0 {
		return nil, verrf("没有已建成的渠道，无法测试")
	}
	// 行按 id ASC 出，并列（名单数相同）时首个即 id 最小
	best := &rows[0]
	for i := 1; i < len(rows); i++ {
		if frozenModelsCount(rows[i].Models) > frozenModelsCount(best.Models) {
			best = &rows[i]
		}
	}
	return best, nil
}

// clientForTestRow 为目标行建站点客户端（凭据坏/站点不在场立即报，不让
// 后台任务空转一轮才败）；密钥盒一并回给调用方做脱敏展示。
func (e *Keys) clientForTestRow(ctx context.Context, siteId int) (platform.SiteAPI, *secret.Key, error) {
	box, err := requireMasterBox()
	if err != nil {
		return nil, nil, err
	}
	var site models.Site
	if err := e.Orm.WithContext(ctx).First(&site, "id = ?", siteId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, verrf("站点不存在或已删除")
		}
		e.Log.Errorf("nasub submit test site: %s", err)
		return nil, nil, err
	}
	client, err := SiteClient(e.Orm, box, site)
	if err != nil {
		return nil, nil, verrf("%s", MaskClientErr(err))
	}
	return client, box, nil
}
