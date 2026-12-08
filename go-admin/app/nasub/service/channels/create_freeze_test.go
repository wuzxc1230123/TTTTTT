package channels

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/connection"
	"go-admin/app/nasub/service/newapi"
)

// 上号冻结的模型清单，端到端：一次匹配上号命中模型范围不同的两个模板，
// 每个渠道行冻结的是它与**自己**模板的交集（模板顺序）——不是整份请求，
// 两个渠道各带各的；实际推给那个站点的就是这份清单。辅助函数与存储层
// 各有测试，这一条钉的是把它们接起来的那一步。

var createFreezeDBRun atomic.Int64

// createFreezeAPI 是一个站点的替身：建渠道时记下请求里的模型清单与标签，
// 按次序发远端 id。读回（回填缓存用：列表读不到就按 id 点读）让它失败——
// 那里只记日志，不碰落库。
type createFreezeAPI struct {
	newapi.PoolAPI
	pushed    []string
	pushedTag []string
	next      int
}

func (f *createFreezeAPI) CreateChannel(_ context.Context, req newapi.CreateRequest) ([]int, error) {
	f.pushed = append(f.pushed, req.Channel.Models)
	f.pushedTag = append(f.pushedTag, req.Channel.Tag)
	f.next++
	return []int{f.next}, nil
}

func (f *createFreezeAPI) RecentChannels(context.Context, int) ([]newapi.ListedChannel, int, error) {
	return nil, 0, errors.New("reading the fresh list back is not part of this test")
}

func (f *createFreezeAPI) Channel(context.Context, int) (newapi.Channel, error) {
	return newapi.Channel{}, errors.New("reading the fresh channel back is not part of this test")
}

func TestCreateFreezesEachChannelsOwnIntersection(t *testing.T) {
	home, far := &createFreezeAPI{next: 1000}, &createFreezeAPI{next: 2000}
	previous := runtime.SwapPools(connection.Fixed(
		&connection.Pool{ID: 901, Name: "home", QuotaPerUnit: 500000, AcceptNew: true, API: home},
		&connection.Pool{ID: 902, Name: "far", QuotaPerUnit: 500000, AcceptNew: true, API: far},
	))
	t.Cleanup(func() { runtime.SwapPools(previous) })

	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s-%d?mode=memory&cache=shared", t.Name(), createFreezeDBRun.Add(1))), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	// 停用模型名单读不到就不提交（fail-closed）：基座带上这张表。
	for _, m := range []any{&models.Supply{}, &models.Channel{}, &models.ChannelPlacement{}, &models.Template{},
		&models.ChannelGroup{}, &models.Pool{}, &models.ProxyPoolItem{}, &models.PortalProfile{}, &models.TypeModels{}} {
		if err := db.AutoMigrate(m); err != nil {
			t.Fatalf("migrate %T: %v", m, err)
		}
	}
	// An admin submitting their own key: no supplier profile, no requested owner.
	if err := db.Exec(`CREATE TABLE sys_user (user_id INTEGER PRIMARY KEY, create_by BIGINT)`).Error; err != nil {
		t.Fatalf("create sys_user: %v", err)
	}
	if err := db.Exec(`INSERT INTO sys_user (user_id, create_by) VALUES (7, 0)`).Error; err != nil {
		t.Fatalf("seed the caller: %v", err)
	}
	for _, p := range []models.Pool{
		{Id: 901, Name: "home", BaseUrl: "https://home.example"},
		{Id: 902, Name: "far", BaseUrl: "https://far.example"},
	} {
		p.AcceptNew = true
		if err := db.Create(&p).Error; err != nil {
			t.Fatalf("seed pool %d: %v", p.Id, err)
		}
	}
	group := models.ChannelGroup{Name: "g-freeze", ChannelType: 1, SettleRate: 1, Enabled: true}
	if err := db.Create(&group).Error; err != nil {
		t.Fatalf("seed the group: %v", err)
	}
	// Three templates of the group, listed by name: A's range covers the whole
	// request on the home site, B's covers part of it on the far site, C's has
	// nothing in common with it (not a hit).
	for _, tpl := range []models.Template{
		{Name: "A-wide", GroupIds: fmt.Sprint(group.Id), ChannelType: 1, BaseUrl: "https://a.example", Models: "a,b,c", GroupName: "default", PoolId: 901, Enabled: true},
		{Name: "B-narrow", GroupIds: fmt.Sprint(group.Id), ChannelType: 1, BaseUrl: "https://b.example", Models: "a,c,d", GroupName: "default", PoolId: 902, Enabled: true},
		{Name: "C-disjoint", GroupIds: fmt.Sprint(group.Id), ChannelType: 1, BaseUrl: "https://a.example", Models: "x,y", GroupName: "default", PoolId: 901, Enabled: true},
	} {
		if err := db.Create(&tpl).Error; err != nil {
			t.Fatalf("seed template %s: %v", tpl.Name, err)
		}
	}

	// The request names its models in neither template's order.
	res, err := Create(context.Background(), db, 7, false, CreateRequest{
		Label: "freeze", Type: 1, GroupID: group.Id, Models: "c,a,b", Mode: "single", Key: "sk-test",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if len(res.Channels) != 2 || len(res.Matches) != 2 {
		t.Fatalf("%d channels and %d matches, want 2 and 2 (the disjoint template is no hit)", len(res.Channels), len(res.Matches))
	}

	var rows []models.Channel
	if err := db.Order("id").Find(&rows).Error; err != nil {
		t.Fatalf("read the channels: %v", err)
	}
	for i, want := range []string{"a,b,c", "a,c"} {
		if got := rows[i].ModelsUpload; got != want {
			t.Errorf("channel %d froze models_upload = %q, want %q — its own intersection with its template", rows[i].Id, got, want)
		}
		// At creation the pushed configuration says the same: the two only
		// part when the range is edited later.
		if got := ParseSpec(rows[i].Spec).Models; got != want {
			t.Errorf("channel %d was recorded with spec.models = %q, want %q", rows[i].Id, got, want)
		}
	}
	// And that list is exactly what each site was asked for.
	if len(home.pushed) != 1 || home.pushed[0] != "a,b,c" {
		t.Errorf("the home site was asked for %v, want one channel with a,b,c", home.pushed)
	}
	if len(far.pushed) != 1 || far.pushed[0] != "a,c" {
		t.Errorf("the far site was asked for %v, want one channel with a,c", far.pushed)
	}
	// The batch keeps the request as it was submitted.
	var supply models.Supply
	if err := db.First(&supply, "id = ?", res.SupplyID).Error; err != nil {
		t.Fatalf("read the supply: %v", err)
	}
	if supply.Models != "c,a,b" {
		t.Errorf("the batch's models = %q, want the request as submitted (c,a,b)", supply.Models)
	}
	// Both sites were asked with the generated batch name in the tag column:
	// one submission, one tag, every channel it created carries it.
	if len(home.pushedTag) != 1 || home.pushedTag[0] != res.Label {
		t.Errorf("the home site was asked with tag %v, want the batch name %q", home.pushedTag, res.Label)
	}
	if len(far.pushedTag) != 1 || far.pushedTag[0] != res.Label {
		t.Errorf("the far site was asked with tag %v, want the batch name %q", far.pushedTag, res.Label)
	}
	// The tag rides the frozen spec too: a re-push or a site-side config edit
	// carries it (spec.Extra is what those paths send).
	if got := ParseSpec(rows[0].Spec).Extra.Tag; got != res.Label {
		t.Errorf("the frozen spec tag = %q, want the batch name %q", got, res.Label)
	}
}
