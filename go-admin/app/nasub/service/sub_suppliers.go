package service

import (
	"context"
	"errors"
	"strings"

	"github.com/go-admin-team/go-admin-core/v2/sdk/service"
	"gorm.io/gorm"

	adminmodels "go-admin/app/admin/models"
	"go-admin/app/nasub/dbx"
	"go-admin/app/nasub/models"
	"go-admin/app/nasub/service/dto"
)

const (
	subSupplierNickMax = 64
	subSupplierPassMin = 6
	subSupplierPassMax = 64
	subSupplierNameMax = 32
	// sys_user.status 的框架口径：'2' 正常（可登录），'1' 停用。
	subSupplierStatusEnabled  = "2"
	subSupplierStatusDisabled = "1"
)

// SubSuppliers 子供应商管理：固定挂默认「子供应商」角色（role_key =
// nasub_portal_sub，1818000000000 播种，不挑角色）的后台登录账号。父子
// 链接就是 sys_user.create_by。两个门两套口径：管理端（「配置与运维 · 子
// 供应商管理」页）全量——所有人的子供应商（谁建的都列，creatorUsername
// 标归属，编辑/启停同样覆盖全量）；工作台（/nasub/portal/sub-suppliers）
// 自建——只看/只管自己创建的，创建的唯一入口也在这边。结算仍各账各结
// （settlements 的口径不变）。
type SubSuppliers struct {
	service.Service
}

// subRole 默认「子供应商」角色；迁移没跑过的库上缺行，给一口人话。
func (e *SubSuppliers) subRole(ctx context.Context) (*adminmodels.SysRole, error) {
	var role adminmodels.SysRole
	if err := e.Orm.WithContext(ctx).First(&role, "role_key = ?", models.RoleKeyPortalSub).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, verrf("子供应商角色未初始化（请先执行数据库迁移）")
		}
		e.Log.Errorf("nasub sub supplier role: %s", err)
		return nil, err
	}
	return &role, nil
}

// List 管理端全量清单（服务端分页，id 正序）：**所有人的**子供应商——只认
// 「挂着默认子供应商角色」这一条，不看 create_by（供应商在工作台建的名
// 下账号全在这里）；keyword 对用户名/昵称模糊匹配，status 过滤（"2"/"1"，
// 空 = 全部）。每行解析 creatorUsername 标归属。
func (e *SubSuppliers) List(ctx context.Context, req dto.SubSupplierGetPageReq, list *[]dto.SubSupplierView, count *int64) error {
	return e.list(ctx, req, 0, list, count)
}

// ListMine 工作台清单：范围 = 当前调用者创建的 + 挂默认「子供应商」角色
// 的账号；过滤口径与管理端一致。
func (e *SubSuppliers) ListMine(ctx context.Context, req dto.SubSupplierGetPageReq, callerId int, list *[]dto.SubSupplierView, count *int64) error {
	return e.list(ctx, req, callerId, list, count)
}

// list 清单实现：ownerId 传 0 = 管理端全量（不按创建者收敛）；传调用者
// id = 工作台口径，只列该创建者的。
func (e *SubSuppliers) list(ctx context.Context, req dto.SubSupplierGetPageReq, ownerId int, list *[]dto.SubSupplierView, count *int64) error {
	q := e.Orm.WithContext(ctx).Model(&adminmodels.SysUser{}).
		Joins("JOIN sys_role ON sys_role.role_id = sys_user.role_id").
		Where("sys_role.role_key = ?", models.RoleKeyPortalSub)
	if ownerId > 0 {
		q = q.Where("sys_user.create_by = ?", ownerId)
	}
	if kw := strings.TrimSpace(req.Keyword); kw != "" {
		like := "%" + dbx.EscapeLike(kw) + "%"
		q = q.Where("sys_user.username LIKE ?"+dbx.LikeEscape(e.Orm)+
			" OR sys_user.nick_name LIKE ?"+dbx.LikeEscape(e.Orm), like, like)
	}
	if req.Status != "" {
		q = q.Where("sys_user.status = ?", req.Status)
	}
	// createdFrom/createdTo 是精确到秒的闭区间（前端 datetimerange，默认止于
	// 23:59:59）；created_at 是 datetime(3)，to 端 +1s 补足该秒内的毫秒。
	if req.CreatedFrom > 0 { q = q.Where("sys_user.created_at >= FROM_UNIXTIME(?)", req.CreatedFrom) }
	if req.CreatedTo > 0 { q = q.Where("sys_user.created_at < FROM_UNIXTIME(?)", req.CreatedTo+1) }
	if err := q.Count(count).Error; err != nil {
		e.Log.Errorf("nasub sub supplier count: %s", err)
		return err
	}
	var rows []adminmodels.SysUser
	if err := dbx.PageScope(q.Order("sys_user.user_id ASC"), req.GetPageIndex(), req.GetPageSize()).
		Find(&rows).Error; err != nil {
		e.Log.Errorf("nasub sub supplier page: %s", err)
		return err
	}
	*list = e.views(ctx, rows)
	return nil
}

// Create 工作台创建一个子供应商（供应商给名下添登录账号）：调用者必须有
// 供应商档案且不是子供应商自己（casbin 只授 nasub_portal，这里是第二道）；
// 账号固定挂默认「子供应商」角色、折扣分组继承创建者的绑定（创建时不挑
// 分组——分组是管理侧的定价面，供应商只往下传自己的）。单事务落
// sys_user + nasub_portal_profile——没有 profile 行的子账号会被
// WorkbenchGuard 挡在所有工作台路由外，必须一起建。
func (e *SubSuppliers) Create(ctx context.Context, callerId int, req dto.SubSupplierCreateReq) (*dto.SubSupplierView, error) {
	// ---- 1. 调用者：有档案、且不是子供应商 ----
	var profile models.PortalProfile
	err := e.Orm.WithContext(ctx).First(&profile, "user_id = ?", callerId).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, verrf("仅供应商可以创建子供应商")
	}
	if err != nil {
		e.Log.Errorf("nasub sub supplier caller profile: %s", err)
		return nil, err
	}
	if profile.Level == models.LevelSub {
		return nil, verrf("子供应商不能再创建子供应商")
	}

	// ---- 2. 字段：用户名/密码/昵称 ----
	username := strings.TrimSpace(req.Username)
	if username == "" || len([]rune(username)) > subSupplierNameMax {
		return nil, verrf("请填写用户名（最多 32 个字符）")
	}
	if len(req.Password) < subSupplierPassMin || len(req.Password) > subSupplierPassMax {
		return nil, verrf("请填写密码（6 至 64 个字符）")
	}
	nickName := strings.TrimSpace(req.NickName)
	if len([]rune(nickName)) > subSupplierNickMax {
		return nil, verrf("昵称最多 64 个字符")
	}

	// ---- 3. 角色与重名 ----
	role, err := e.subRole(ctx)
	if err != nil {
		return nil, err
	}
	var dup int64
	if err := e.Orm.WithContext(ctx).Model(&adminmodels.SysUser{}).
		Where("username = ?", username).Count(&dup).Error; err != nil {
		e.Log.Errorf("nasub sub supplier dup check: %s", err)
		return nil, err
	}
	if dup > 0 {
		return nil, verrf("用户名已存在")
	}

	// ---- 4. 落库：sys_user + 档案，一个事务 ----
	row := adminmodels.SysUser{
		Username: username, NickName: nickName, Password: req.Password,
		RoleId: role.RoleId, Status: subSupplierStatusEnabled,
	}
	row.CreateBy = callerId
	if err := row.Encrypt(); err != nil {
		e.Log.Errorf("nasub sub supplier hash: %s", err)
		return nil, err
	}
	if err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		return tx.Create(&models.PortalProfile{
			UserId: row.UserId, Level: models.LevelSub, DiscountGroupId: profile.DiscountGroupId,
		}).Error
	}); err != nil {
		e.Log.Errorf("nasub sub supplier create: %s", err)
		return nil, err
	}
	view := e.view(row, role.RoleName, e.creatorName(ctx, callerId))
	return &view, nil
}

// Update 管理端编辑一个子供应商（全量口径）：谁建的都能改；昵称与密码
// （留空不改）两样，用户名是登录身份、角色是本页口径，都不许动。行必须
// 挂子供应商角色（防止管理端点变成改任意账号的口子）。
func (e *SubSuppliers) Update(ctx context.Context, id int, req dto.SubSupplierUpdateReq) (*dto.SubSupplierView, error) {
	return e.update(ctx, id, req, 0)
}

// UpdateMine 工作台编辑：仅限自己创建且挂着子供应商角色的行。
func (e *SubSuppliers) UpdateMine(ctx context.Context, id int, req dto.SubSupplierUpdateReq, callerId int) (*dto.SubSupplierView, error) {
	return e.update(ctx, id, req, callerId)
}

// update 编辑实现：ownerId 传 0 = 管理端全量（不限创建者）；传调用者
// id = 工作台口径，仅限该创建者的行。
func (e *SubSuppliers) update(ctx context.Context, id int, req dto.SubSupplierUpdateReq, ownerId int) (*dto.SubSupplierView, error) {
	nickName := strings.TrimSpace(req.NickName)
	if len([]rune(nickName)) > subSupplierNickMax {
		return nil, verrf("昵称最多 64 个字符")
	}
	if req.Password != "" && (len(req.Password) < subSupplierPassMin || len(req.Password) > subSupplierPassMax) {
		return nil, verrf("密码须为 6 至 64 个字符（留空则不修改）")
	}
	role, err := e.subRole(ctx)
	if err != nil {
		return nil, err
	}
	lookup := e.Orm.WithContext(ctx).Where("user_id = ?", id)
	if ownerId > 0 {
		lookup = lookup.Where("create_by = ?", ownerId)
	}
	var row adminmodels.SysUser
	if err := lookup.First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, verrf("子供应商不存在")
		}
		e.Log.Errorf("nasub sub supplier get: %s", err)
		return nil, err
	}
	if row.RoleId != role.RoleId {
		return nil, verrf("该账号不是子供应商")
	}
	updates := map[string]interface{}{"nick_name": nickName}
	if req.Password != "" {
		row.Password = req.Password // Encrypt 落库前哈希
		if err := row.Encrypt(); err != nil {
			e.Log.Errorf("nasub sub supplier hash: %s", err)
			return nil, err
		}
		updates["password"] = row.Password
	}
	if err := e.Orm.WithContext(ctx).Model(&adminmodels.SysUser{}).
		Where("user_id = ?", row.UserId).Updates(updates).Error; err != nil {
		e.Log.Errorf("nasub sub supplier update: %s", err)
		return nil, err
	}
	row.NickName = nickName
	view := e.view(row, role.RoleName, e.creatorName(ctx, row.CreateBy))
	return &view, nil
}

// SetStatus 管理端启停（全量口径）：谁建的都能停/启；行必须挂子供应商角色
// （同上，防越权面）。停用后框架登录链直接拒登（旧 JWT 由 ActiveGuard 按
// 请求即时挡住）。
func (e *SubSuppliers) SetStatus(ctx context.Context, id int, enabled bool) error {
	role, err := e.subRole(ctx)
	if err != nil {
		return err
	}
	var row adminmodels.SysUser
	if err := e.Orm.WithContext(ctx).First(&row, "user_id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return verrf("子供应商不存在")
		}
		e.Log.Errorf("nasub sub supplier get: %s", err)
		return err
	}
	if row.RoleId != role.RoleId {
		return verrf("该账号不是子供应商")
	}
	return e.setStatus(ctx, row, enabled)
}

// SetStatusMine 工作台启停：仅限自己创建的行。
func (e *SubSuppliers) SetStatusMine(ctx context.Context, id int, enabled bool, callerId int) error {
	var row adminmodels.SysUser
	if err := e.Orm.WithContext(ctx).First(&row, "user_id = ? AND create_by = ?", id, callerId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return verrf("子供应商不存在")
		}
		e.Log.Errorf("nasub sub supplier get: %s", err)
		return err
	}
	return e.setStatus(ctx, row, enabled)
}

// setStatus 落状态：停用后框架登录链直接拒登（旧 JWT 由 ActiveGuard 按请求
// 即时挡住）。
func (e *SubSuppliers) setStatus(ctx context.Context, row adminmodels.SysUser, enabled bool) error {
	status := subSupplierStatusDisabled
	if enabled {
		status = subSupplierStatusEnabled
	}
	if err := e.Orm.WithContext(ctx).Model(&adminmodels.SysUser{}).
		Where("user_id = ?", row.UserId).
		Update("status", status).Error; err != nil {
		e.Log.Errorf("nasub sub supplier status: %s", err)
		return err
	}
	return nil
}

// views 批量解析角色名与创建者用户名（各一张 map，不逐行 join）。
func (e *SubSuppliers) views(ctx context.Context, rows []adminmodels.SysUser) []dto.SubSupplierView {
	roleNames := make(map[int]string, len(rows))
	creatorIds := make([]int, 0, len(rows))
	seen := make(map[int]bool, len(rows))
	for _, r := range rows {
		roleNames[r.RoleId] = ""
		if r.CreateBy > 0 && !seen[r.CreateBy] {
			seen[r.CreateBy] = true
			creatorIds = append(creatorIds, r.CreateBy)
		}
	}
	if len(rows) > 0 {
		var roles []adminmodels.SysRole
		ids := make([]int, 0, len(roleNames))
		for id := range roleNames {
			ids = append(ids, id)
		}
		if err := e.Orm.WithContext(ctx).Model(&adminmodels.SysRole{}).
			Where("role_id IN ?", ids).Find(&roles).Error; err == nil {
			for _, role := range roles {
				roleNames[role.RoleId] = role.RoleName
			}
		}
	}
	creatorNames := e.creatorNames(ctx, creatorIds)
	out := make([]dto.SubSupplierView, 0, len(rows))
	for _, r := range rows {
		out = append(out, e.view(r, roleNames[r.RoleId], creatorNames[r.CreateBy]))
	}
	return out
}

// creatorName 解析一个创建者的用户名；行已删或 create_by 为 0 回空串。
func (e *SubSuppliers) creatorName(ctx context.Context, id int) string {
	if id <= 0 {
		return ""
	}
	names := e.creatorNames(ctx, []int{id})
	return names[id]
}

// creatorNames 批量解析创建者用户名（create_by → username）；查不到的键
// 不进 map（map 取值零值 = 空串，前端把空串画成「—」）。
func (e *SubSuppliers) creatorNames(ctx context.Context, ids []int) map[int]string {
	names := make(map[int]string, len(ids))
	if len(ids) == 0 {
		return names
	}
	var creators []adminmodels.SysUser
	if err := e.Orm.WithContext(ctx).Model(&adminmodels.SysUser{}).
		Where("user_id IN ?", ids).Find(&creators).Error; err == nil {
		for _, c := range creators {
			names[c.UserId] = c.Username
		}
	}
	return names
}

func (e *SubSuppliers) view(r adminmodels.SysUser, roleName, creatorName string) dto.SubSupplierView {
	return dto.SubSupplierView{
		Id: r.UserId, Username: r.Username, NickName: r.NickName,
		RoleId: r.RoleId, RoleName: roleName, CreatorUsername: creatorName,
		Enabled:   r.Status == subSupplierStatusEnabled,
		CreatedAt: r.CreatedAt.Unix(),
	}
}
