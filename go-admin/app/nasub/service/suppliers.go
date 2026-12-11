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
	supplierNameMax = 32
	supplierNickMax = 64
	supplierPassMin = 6
	supplierPassMax = 64
	// sys_user.status 的框架口径：'2' 正常（可登录），'1' 停用。
	supplierStatusEnabled  = "2"
	supplierStatusDisabled = "1"
)

// Suppliers 供应商管理（「配置与运维 · 供应商管理」页）：管理员创建的后台
// 登录账号，固定挂默认「供应商」角色（role_key = nasub_portal，1827000000000
// 播种，不挑角色），创建时必选一个折扣分组——绑定落在随账号一并登记的
// 供应商档案（nasub_portal_profile，Level 1）上，编辑可换组。父子链接就是
// sys_user.create_by——清单硬限当前调用者创建的账号，与系统管理页的全量
// 用户、子供应商管理页互不重叠。
type Suppliers struct {
	service.Service
}

// supplierRole 默认「供应商」角色；迁移没跑过的库上缺行，给一口人话。
func (e *Suppliers) supplierRole(ctx context.Context) (*adminmodels.SysRole, error) {
	var role adminmodels.SysRole
	if err := e.Orm.WithContext(ctx).First(&role, "role_key = ?", models.RoleKeyPortal).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, verrf("供应商角色未初始化（请先执行数据库迁移）")
		}
		e.Log.Errorf("nasub supplier role: %s", err)
		return nil, err
	}
	return &role, nil
}

// chosenGroup 校验创建/编辑选定的折扣分组：必选、必须存在且启用（停用即整组
// 退出选用范围，不许再挂新账号）。返回行供调用者复用。
func (e *Suppliers) chosenGroup(ctx context.Context, id int) (*models.DiscountGroup, error) {
	if id <= 0 {
		return nil, verrf("请选择折扣分组")
	}
	var row models.DiscountGroup
	if err := e.Orm.WithContext(ctx).First(&row, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, verrf("折扣分组不存在或已停用")
		}
		e.Log.Errorf("nasub supplier group: %s", err)
		return nil, err
	}
	if !row.Enabled {
		return nil, verrf("折扣分组不存在或已停用")
	}
	return &row, nil
}

// List 供应商清单（服务端分页，id 正序）：范围 = 自己创建的 + 挂默认
// 「供应商」角色的账号；keyword 对用户名/昵称模糊匹配，status 过滤
// （"2"/"1"，空 = 全部）。折扣分组名按档案行批量解析。
func (e *Suppliers) List(ctx context.Context, req dto.SupplierGetPageReq, callerId int, list *[]dto.SupplierView, count *int64) error {
	q := e.Orm.WithContext(ctx).Model(&adminmodels.SysUser{}).
		Joins("JOIN sys_role ON sys_role.role_id = sys_user.role_id").
		Where("sys_user.create_by = ? AND sys_role.role_key = ?", callerId, models.RoleKeyPortal)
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
	if req.CreatedFrom > 0 {
		q = q.Where("sys_user.created_at >= FROM_UNIXTIME(?)", req.CreatedFrom)
	}
	if req.CreatedTo > 0 {
		q = q.Where("sys_user.created_at < FROM_UNIXTIME(?)", req.CreatedTo+1)
	}
	if err := q.Count(count).Error; err != nil {
		e.Log.Errorf("nasub supplier count: %s", err)
		return err
	}
	var rows []adminmodels.SysUser
	if err := dbx.PageScope(q.Order("sys_user.user_id ASC"), req.GetPageIndex(), req.GetPageSize()).
		Find(&rows).Error; err != nil {
		e.Log.Errorf("nasub supplier page: %s", err)
		return err
	}
	*list = e.views(ctx, rows)
	return nil
}

// Create 建供应商：角色固定默认「供应商」（表单里没有角色位），折扣分组
// 必选；可登录后台、按该角色配置的菜单工作。父链接 = create_by，状态 '2'
// 直接可登录；密码哈希走模型同款 Encrypt（框架登录链可校验）；供应商档案
// （Level 1 + 分组绑定）随账号在同一事务里落库。
func (e *Suppliers) Create(ctx context.Context, req dto.SupplierCreateReq, by int) (*dto.SupplierView, error) {
	username := strings.TrimSpace(req.Username)
	if username == "" || len([]rune(username)) > supplierNameMax {
		return nil, verrf("请填写用户名（最多 32 个字符）")
	}
	if len(req.Password) < supplierPassMin || len(req.Password) > supplierPassMax {
		return nil, verrf("请填写密码（6 至 64 个字符）")
	}
	nickName := strings.TrimSpace(req.NickName)
	if len([]rune(nickName)) > supplierNickMax {
		return nil, verrf("昵称最多 64 个字符")
	}
	role, err := e.supplierRole(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := e.chosenGroup(ctx, req.DiscountGroupId); err != nil {
		return nil, err
	}
	var dup int64
	if err := e.Orm.WithContext(ctx).Model(&adminmodels.SysUser{}).
		Where("username = ?", username).Count(&dup).Error; err != nil {
		e.Log.Errorf("nasub supplier unique: %s", err)
		return nil, err
	}
	if dup > 0 {
		return nil, verrf("用户名已存在")
	}
	row := adminmodels.SysUser{
		Username: username, NickName: nickName,
		Password: req.Password, // Encrypt 落库前哈希
		RoleId:   role.RoleId, Status: supplierStatusEnabled,
	}
	row.CreateBy = by
	if err := row.Encrypt(); err != nil {
		e.Log.Errorf("nasub supplier hash: %s", err)
		return nil, err
	}
	if err := e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		profile := models.PortalProfile{
			UserId: row.UserId, Level: models.LevelSupplier, DiscountGroupId: req.DiscountGroupId,
		}
		return tx.Create(&profile).Error
	}); err != nil {
		e.Log.Errorf("nasub supplier create: %s", err)
		return nil, err
	}
	groupId, groupName := e.profileGroup(ctx, row.UserId)
	view := e.view(row, role.RoleName, groupId, groupName)
	return &view, nil
}

// Update 编辑一个供应商：昵称、密码（留空不改）与折扣分组（可换，须存在
// 且启用）三样；用户名是登录身份、角色是本页口径，都不许动。仅限自己创建
// 且挂着供应商角色的行。
func (e *Suppliers) Update(ctx context.Context, id int, req dto.SupplierUpdateReq, callerId int) (*dto.SupplierView, error) {
	nickName := strings.TrimSpace(req.NickName)
	if len([]rune(nickName)) > supplierNickMax {
		return nil, verrf("昵称最多 64 个字符")
	}
	if req.Password != "" && (len(req.Password) < supplierPassMin || len(req.Password) > supplierPassMax) {
		return nil, verrf("密码须为 6 至 64 个字符（留空则不修改）")
	}
	role, err := e.supplierRole(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := e.chosenGroup(ctx, req.DiscountGroupId); err != nil {
		return nil, err
	}
	var row adminmodels.SysUser
	if err := e.Orm.WithContext(ctx).First(&row, "user_id = ? AND create_by = ?", id, callerId).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, verrf("供应商不存在")
		}
		e.Log.Errorf("nasub supplier get: %s", err)
		return nil, err
	}
	if row.RoleId != role.RoleId {
		return nil, verrf("该账号不是供应商")
	}
	updates := map[string]interface{}{"nick_name": nickName}
	if req.Password != "" {
		row.Password = req.Password // Encrypt 落库前哈希
		if err := row.Encrypt(); err != nil {
			e.Log.Errorf("nasub supplier hash: %s", err)
			return nil, err
		}
		updates["password"] = row.Password
	}
	err = e.Orm.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&adminmodels.SysUser{}).
			Where("user_id = ?", row.UserId).Updates(updates).Error; err != nil {
			return err
		}
		// 分组绑定落在档案行上；档案随账号创建，FirstOrCreate 只兜存量缺行。
		profile := models.PortalProfile{UserId: row.UserId}
		return tx.Where("user_id = ?", row.UserId).
			Assign(models.PortalProfile{Level: models.LevelSupplier, DiscountGroupId: req.DiscountGroupId}).
			FirstOrCreate(&profile).Error
	})
	if err != nil {
		e.Log.Errorf("nasub supplier update: %s", err)
		return nil, err
	}
	row.NickName = nickName
	groupId, groupName := e.profileGroup(ctx, row.UserId)
	view := e.view(row, role.RoleName, groupId, groupName)
	return &view, nil
}

// SetStatus 启停一个供应商：仅限自己创建的行。停用后框架登录链直接拒登
// （旧 JWT 由 ActiveGuard 按请求即时挡住）。
func (e *Suppliers) SetStatus(ctx context.Context, id int, enabled bool, callerId int) error {
	status := supplierStatusDisabled
	if enabled {
		status = supplierStatusEnabled
	}
	res := e.Orm.WithContext(ctx).Model(&adminmodels.SysUser{}).
		Where("user_id = ? AND create_by = ?", id, callerId).
		Update("status", status)
	if res.Error != nil {
		e.Log.Errorf("nasub supplier status: %s", res.Error)
		return res.Error
	}
	if res.RowsAffected == 0 {
		// 复核带归属条件：行在且属于调用者 = 同值启停；行在不属于 = 权限
		// 边界仍按「不存在」回（不泄露他人行的存在性）
		if rowsExist(ctx, e.Orm, &adminmodels.SysUser{}, "user_id = ? AND create_by = ?", id, callerId) {
			return nil
		}
		return verrf("供应商不存在")
	}
	return nil
}

// views 批量解析角色名与折扣分组（两张 map，不逐行 join）。
func (e *Suppliers) views(ctx context.Context, rows []adminmodels.SysUser) []dto.SupplierView {
	roleNames := make(map[int]string, len(rows))
	userIds := make([]int, 0, len(rows))
	for _, r := range rows {
		roleNames[r.RoleId] = ""
		userIds = append(userIds, r.UserId)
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
	groupIDs, groupNames := e.groupBindings(ctx, userIds)
	out := make([]dto.SupplierView, 0, len(rows))
	for _, r := range rows {
		out = append(out, e.view(r, roleNames[r.RoleId], groupIDs[r.UserId], groupNames[r.UserId]))
	}
	return out
}

// groupBindings 一批账号的折扣分组绑定：档案行带 group id，分组名按 id 批量
// 查（组不可删只可停用，绑定永远可解析；停用组照实名展示）。
func (e *Suppliers) groupBindings(ctx context.Context, userIds []int) (map[int]int, map[int]string) {
	idsOf := make(map[int]int, len(userIds))
	names := make(map[int]string, len(userIds))
	if len(userIds) == 0 {
		return idsOf, names
	}
	var profiles []models.PortalProfile
	if err := e.Orm.WithContext(ctx).Model(&models.PortalProfile{}).
		Where("user_id IN ?", userIds).Find(&profiles).Error; err != nil {
		e.Log.Errorf("nasub supplier profiles: %s", err)
		return idsOf, names
	}
	groupIds := make([]int, 0, len(profiles))
	for _, p := range profiles {
		idsOf[p.UserId] = p.DiscountGroupId
		if p.DiscountGroupId > 0 {
			groupIds = append(groupIds, p.DiscountGroupId)
		}
	}
	if len(groupIds) > 0 {
		var groups []models.DiscountGroup
		if err := e.Orm.WithContext(ctx).Model(&models.DiscountGroup{}).
			Where("id IN ?", groupIds).Find(&groups).Error; err == nil {
			for _, g := range groups {
				names[g.Id] = g.Name
			}
		}
	}
	for _, p := range profiles {
		names[p.UserId] = names[p.DiscountGroupId]
	}
	return idsOf, names
}

// profileGroup 单个账号的折扣分组绑定（创建/编辑后的单行回显走这里）。
func (e *Suppliers) profileGroup(ctx context.Context, userId int) (int, string) {
	ids, names := e.groupBindings(ctx, []int{userId})
	return ids[userId], names[userId]
}

func (e *Suppliers) view(r adminmodels.SysUser, roleName string, groupId int, groupName string) dto.SupplierView {
	return dto.SupplierView{
		Id: r.UserId, Username: r.Username, NickName: r.NickName,
		RoleId: r.RoleId, RoleName: roleName,
		DiscountGroupId:   groupId,
		DiscountGroupName: groupName,
		Enabled:           r.Status == supplierStatusEnabled,
		CreatedAt:         r.CreatedAt.Unix(),
	}
}
