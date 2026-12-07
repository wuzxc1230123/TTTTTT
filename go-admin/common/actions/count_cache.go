package actions

import (
	"fmt"
	"net/url"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

/**
 * 通用分页 COUNT 的短 TTL 缓存。
 *
 * IndexAction / Index 每次请求都跑一遍与列表同条件的全表 COUNT。对翻页平稳
 * 的管理页这没问题,对前端 30s 轮询的台账类列表(请求日志、审计日志),数据
 * 未变时这是一笔纯重复的开销,表越大越贵。
 *
 * 这里把"总数"按 (表, 数据权限, 去掉分页参数后的查询串) 缓存 3 秒:
 *   - 行数据永远实时,只有分页总数可能滞后——删一行后总数在 3 秒内可能
 *     不减,自愈,不阻塞任何交互;
 *   - singleflight 保证同一键的并发请求只有一个 COUNT 在跑;
 *   - TTL 同时是跨实例部署时的陈旧上界:写路径不做进程间失效,3 秒后
 *     任何实例都必然回源。
 *
 * 键里编入数据权限四元组(scope/user/dept/role),因为 Permission scope 会
 * 把不同角色看到的行集分开;查询串编码的是搜索条件本身,分页参数被剥掉,
 * 翻页共享同一份总数。
 */

const (
	countCacheTTL    = 3 * time.Second
	countCacheMaxKey = 4096
)

type countCacheEntry struct {
	value int64
	at    time.Time
}

var (
	countCacheMu    sync.RWMutex
	countCacheMap   = make(map[string]countCacheEntry)
	countCacheGroup singleflight.Group
)

// cachedCount 返回 key 对应的总数;未命中时调 fetch 回源并写入缓存。
// fetch 的错误原样返回,绝不把缓存 miss 变成零计数。
func cachedCount(key string, fetch func() (int64, error)) (int64, error) {
	if n, ok := loadCountCache(key); ok {
		return n, nil
	}

	v, err, _ := countCacheGroup.Do(key, func() (interface{}, error) {
		// 等待期间可能已有同伴写回,再查一次。
		if n, ok := loadCountCache(key); ok {
			return n, nil
		}
		n, err := fetch()
		if err != nil {
			return nil, err
		}
		countCacheMu.Lock()
		if len(countCacheMap) >= countCacheMaxKey {
			pruneCountCacheLocked()
		}
		countCacheMap[key] = countCacheEntry{value: n, at: time.Now()}
		countCacheMu.Unlock()
		return n, nil
	})
	if err != nil {
		return 0, err
	}
	return v.(int64), nil
}

func loadCountCache(key string) (int64, bool) {
	countCacheMu.RLock()
	entry, ok := countCacheMap[key]
	countCacheMu.RUnlock()
	if ok && time.Since(entry.at) < countCacheTTL {
		return entry.value, true
	}
	return 0, false
}

// pruneCountCacheLocked 先清过期键;清完仍满(瞬时键洪峰)就整体重置——
// 缓存只有 3 秒视野,重建比逐步淘汰便宜。
func pruneCountCacheLocked() {
	now := time.Now()
	for k, e := range countCacheMap {
		if now.Sub(e.at) >= countCacheTTL {
			delete(countCacheMap, k)
		}
	}
	if len(countCacheMap) >= countCacheMaxKey {
		countCacheMap = make(map[string]countCacheEntry)
	}
}

// countCacheKey 把一次列表查询的总数决定因素编成键。
// 查询串解析失败时原样使用,保证同一请求至少和自己一致。
func countCacheKey(tableName string, p *DataPermission, rawQuery string) string {
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		return tableName + "|" + dpKey(p) + "|" + rawQuery
	}
	// 分页不改变总数;snake/camel 两种写法都剥(core 的 Pagination 与
	// nasub 的分页参数形态可能不同)。
	for _, k := range []string{
		"pageIndex", "pageSize", "page_index", "page_size", "page", "size", "limit", "offset",
	} {
		q.Del(k)
	}
	return tableName + "|" + dpKey(p) + "|" + q.Encode()
}

func dpKey(p *DataPermission) string {
	if p == nil {
		return "nodp"
	}
	return fmt.Sprintf("%s/%d/%d/%d", p.DataScope, p.UserId, p.DeptId, p.RoleId)
}
