// Package nasubimport is the one-shot importer from a running new-api-sub
// (design doc §7): it reads the old system's own PostgreSQL and writes the
// rows into this module's tables, in the order the design fixes —
//
//  1. users: admin_users/portal_users → sys_user, through an id map
//     (the two old tables both number from 1, so the map is what keeps them
//     apart)
//  2. business rows: every user foreign key rewritten through that map,
//     channel local ids kept exactly as they were (they are the lifeline of
//     idempotency and reconciliation — never renumbered)
//  3. pools: rebuilt in their sync-only shape (db_dsn/log_dsn dropped);
//     ciphertext moves byte for byte, which opens only under the same
//     master key and the same AAD, so legacy-sealed pools are imported
//     without their PAT and reported for re-entry
//
// Everything is idempotent: the map table plus exist-checks make a re-run
// skip what it already brought over, so an interrupted import resumes.
package nasubimport

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"time"

	"github.com/go-admin-team/go-admin-core/v2/sdk"
	"github.com/spf13/cobra"

	"github.com/go-admin-team/go-admin-core/v2/config/source/file"
	"github.com/go-admin-team/go-admin-core/v2/sdk/config"

	_ "github.com/jackc/pgx/v5/stdlib" // the old system's own database

	"go-admin/common/database"
	ext "go-admin/config"
	"gorm.io/gorm"
)

var (
	configYml string
	sourceDSN string
	StartCmd  = &cobra.Command{
		Use:     "nasub-import",
		Short:   "Import rows from a running new-api-sub (one-shot, idempotent)",
		Example: "go-admin nasub-import -c config/settings.yml --source postgres://app:...@oldhost:5432/app",
		Run: func(cmd *cobra.Command, args []string) {
			run()
		},
	}
)

func init() {
	StartCmd.PersistentFlags().StringVarP(&configYml, "config", "c", "config/settings.yml", "New system's settings file (its database is written)")
	StartCmd.PersistentFlags().StringVar(&sourceDSN, "source", "", "Old system's own PostgreSQL DSN (read-only)")
}

func run() {
	if sourceDSN == "" {
		fmt.Println("nasub-import: --source is required (the old system's own PostgreSQL DSN)")
		os.Exit(1)
	}
	// The new side comes up exactly the way the server's does, so the
	// importer and the runtime see the same database.
	config.ExtendConfig = &ext.ExtConfig
	config.Setup(file.NewSource(file.WithPath(configYml)), database.Setup)
	orm := sdk.Runtime.GetDbByTenant("*")
	if orm == nil {
		fmt.Println("nasub-import: new database did not open")
		os.Exit(1)
	}

	old, err := sql.Open("pgx", sourceDSN)
	if err != nil {
		fmt.Printf("nasub-import: open old database: %v\n", err)
		os.Exit(1)
	}
	defer old.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	if err := old.PingContext(ctx); err != nil {
		fmt.Printf("nasub-import: reach old database: %v\n", err)
		os.Exit(1)
	}

	imp := &importer{old: old, orm: orm}
	if err := imp.run(ctx); err != nil {
		fmt.Printf("nasub-import: %v\n", err)
		os.Exit(1)
	}
	imp.report()
}

// stats of one run, for the closing report.
type stats struct {
	users, profiles, templates, templatePools int
	channels, placements, settlements, tokens int
	keyBalances, audits, factors              int
	pools, poolSyncs                          int
	logScopeAll                               []string
	legacyPools                               []string
	skipped                                   int // rows already present on a re-run
}

type importer struct {
	old *sql.DB
	orm *gorm.DB
	st  stats
}

func (im *importer) run(ctx context.Context) error {
	if err := im.ensureMapTable(); err != nil {
		return err
	}
	steps := []struct {
		name string
		fn   func(context.Context) error
	}{
		{"users", im.importUsers},
		{"templates", im.importTemplates},
		{"channels", im.importChannels},
		{"settlements", im.importSettlements},
		{"tokens", im.importTokens},
		{"key balances", im.importKeyBalances},
		{"audit logs", im.importAuditLogs},
		{"auth factors", im.importFactors},
		{"pools", im.importPools},
	}
	for _, s := range steps {
		if err := s.fn(ctx); err != nil {
			return fmt.Errorf("%s: %w", s.name, err)
		}
	}
	return nil
}

// ensureMapTable creates the (old_table, old_id) → new_id map the whole run
// reads back from, so a re-run recognizes what it already imported.
func (im *importer) ensureMapTable() error {
	return im.orm.Exec(`CREATE TABLE IF NOT EXISTS nasub_import_map (
		old_table VARCHAR(32) NOT NULL, old_id BIGINT NOT NULL, new_id BIGINT NOT NULL,
		PRIMARY KEY (old_table, old_id))`).Error
}

// mapGet returns the new id an old one mapped to, 0 when none.
func (im *importer) mapGet(oldTable string, oldID int64) (int64, error) {
	var newID int64
	err := im.orm.Raw("SELECT new_id FROM nasub_import_map WHERE old_table = ? AND old_id = ?", oldTable, oldID).Scan(&newID).Error
	return newID, err
}

// mapPut records a mapping.
func (im *importer) mapPut(oldTable string, oldID, newID int64) error {
	return im.orm.Exec("INSERT IGNORE INTO nasub_import_map (old_table, old_id, new_id) VALUES (?, ?, ?)", oldTable, oldID, newID).Error
}

// roleID looks the seeded template role up by key.
func (im *importer) roleID(key string) int {
	var id int
	im.orm.Raw("SELECT role_id FROM sys_role WHERE role_key = ?", key).Scan(&id)
	return id
}

// oldAdmin / oldPortal are one row of either old user table.
type oldAdmin struct {
	ID           int64
	Username     string
	PasswordHash string
	Role         string // super or admin
	Status       int    // 1 active, 2 disabled
}

type oldPortal struct {
	ID           int64
	Username     string
	PasswordHash string
	AdminID      int64
	Status       int
	LogScope     string // '', 'all' or 'self'; '' follows the global setting
}

func (im *importer) oldAdmins(ctx context.Context) ([]oldAdmin, error) {
	rows, err := im.old.QueryContext(ctx, `SELECT id, username, password_hash, role, status FROM admin_users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []oldAdmin
	for rows.Next() {
		var u oldAdmin
		if err := rows.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.Status); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (im *importer) oldPortals(ctx context.Context) ([]oldPortal, error) {
	rows, err := im.old.QueryContext(ctx, `SELECT id, username, password_hash, admin_id, status, log_scope FROM portal_users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []oldPortal
	for rows.Next() {
		var u oldPortal
		if err := rows.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.AdminID, &u.Status, &u.LogScope); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// upsertSysUser inserts or reuses (same username) and returns the id.
// Status maps the old 1=active/2=disabled onto go-admin's '2'=active/'1'=disabled.
func (im *importer) upsertSysUser(username, hash string, status int, roleID, createBy int) (int64, bool, error) {
	var id int64
	if err := im.orm.Raw("SELECT user_id FROM sys_user WHERE username = ?", username).Scan(&id).Error; err != nil {
		return 0, false, err
	}
	if id > 0 {
		return id, false, nil // already there: a re-run, or an account made ahead
	}
	st := map[int]string{1: "2", 2: "1"}[status]
	if st == "" {
		st = "2"
	}
	if err := im.orm.Exec(`INSERT INTO sys_user (username, password, nick_name, status, role_id, create_by)
		VALUES (?, ?, ?, ?, ?, ?)`, username, hash, username, st, roleID, createBy).Error; err != nil {
		return 0, false, err
	}
	if err := im.orm.Raw("SELECT user_id FROM sys_user WHERE username = ?", username).Scan(&id).Error; err != nil {
		return 0, false, err
	}
	return id, true, nil
}

// importUsers: admins first (portal users' create_by maps through them),
// then portal users with their profile rows.
func (im *importer) importUsers(ctx context.Context) error {
	admins, err := im.oldAdmins(ctx)
	if err != nil {
		return err
	}
	superRole, adminRole := im.roleID("nasub_super"), im.roleID("nasub_admin")
	for _, u := range admins {
		if got, _ := im.mapGet("admin_users", u.ID); got > 0 {
			im.st.skipped++
			continue
		}
		role := adminRole
		if u.Role == "super" {
			role = superRole
		}
		newID, added, err := im.upsertSysUser(u.Username, u.PasswordHash, u.Status, role, 0)
		if err != nil {
			return fmt.Errorf("admin %q: %w", u.Username, err)
		}
		if err := im.mapPut("admin_users", u.ID, newID); err != nil {
			return err
		}
		if added {
			im.st.users++
		}
	}

	portal, err := im.oldPortals(ctx)
	if err != nil {
		return err
	}
	portalRole := im.roleID("nasub_portal")
	for _, u := range portal {
		if got, _ := im.mapGet("portal_users", u.ID); got > 0 {
			im.st.skipped++
			continue
		}
		adminID, err := im.mapGet("admin_users", u.AdminID)
		if err != nil {
			return err
		}
		if adminID == 0 {
			return fmt.Errorf("portal user %q: its admin %d was not imported (import order broken)", u.Username, u.AdminID)
		}
		if u.LogScope == "all" {
			im.st.logScopeAll = append(im.st.logScopeAll, u.Username)
		}
		newID, added, err := im.upsertSysUser(u.Username, u.PasswordHash, u.Status, portalRole, int(adminID))
		if err != nil {
			return fmt.Errorf("portal user %q: %w", u.Username, err)
		}
		if err := im.mapPut("portal_users", u.ID, newID); err != nil {
			return err
		}
		if added {
			im.st.users++
		}
		// The supplier mark: pure existence (design doc A2).
		db := im.orm.Exec("INSERT IGNORE INTO nasub_portal_profile (user_id, created_at) VALUES (?, NOW())", newID)
		if db.Error != nil {
			return db.Error
		}
		if db.RowsAffected > 0 {
			im.st.profiles++
		}
	}
	return nil
}

// report prints what the run did and what a human still has to decide.
func (im *importer) report() {
	st := &im.st
	fmt.Println("nasub-import 完成：")
	fmt.Printf("  用户 %d（供应商标记 %d），模板 %d（号池关联 %d），渠道 %d，投放 %d\n",
		st.users, st.profiles, st.templates, st.templatePools, st.channels, st.placements)
	fmt.Printf("  结账 %d，令牌 %d，Key 余额 %d，审计 %d，两步验证因子 %d，号池 %d（同步行 %d）\n",
		st.settlements, st.tokens, st.keyBalances, st.audits, st.factors, st.pools, st.poolSyncs)
	if st.skipped > 0 {
		fmt.Printf("  跳过已导入 %d 行（幂等重跑）\n", st.skipped)
	}
	if len(st.logScopeAll) > 0 {
		fmt.Printf("  旧 log_scope=all 的用户（如需保留，为其角色授予 nasub:logs:scopeAll 或单独建角色）：%s\n",
			join(st.logScopeAll, ", "))
	}
	for _, p := range st.legacyPools {
		fmt.Printf("  号池 %s 的 PAT 是旧版密文（AAD 不同，无法搬运）：请在后台「号池管理」重填 PAT\n", p)
	}
	fmt.Println("后续：每个号池跑一次「测试连接」，需要日志的开启同步并回补，然后抽验渠道推送状态与结算数字。")
}

func join(ss []string, sep string) string {
	out := ""
	for i, s := range ss {
		if i > 0 {
			out += sep
		}
		out += s
	}
	return out
}

var _ = sql.ErrNoRows
