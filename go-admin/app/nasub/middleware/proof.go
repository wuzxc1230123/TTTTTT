package middleware

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-team/go-admin-core/v2/jwtauth/user"
	"github.com/go-admin-team/go-admin-core/v2/sdk/pkg"

	"go-admin/app/nasub/models"
	"go-admin/app/nasub/runtime"
	"go-admin/app/nasub/service/audit"
)

// ProofHeader carries a proof of a sensitive action.
const ProofHeader = "X-NaSub-Proof"

// ErrNoProof is the middleware's refusal, in the envelope's shape.
var errNoProof = errors.New("需要先验证身份（重新输入密码）再执行该操作")

// RequireProof answers with a valid proof for purpose, fresh from this
// caller. A proof is a session window rather than a single use (原 §4.4 的
// 一次性消费改为窗口复用)：一次密码确认覆盖同一 purpose 的连续操作——
// 管理员一轮模板调整不必逐动作重输密码。重放面由签发时的 TTL 封顶
// （extend.nasub.proofttl，默认 300 秒，上限 1800）；每个受保护动作仍
// 各自写审计行，proof 只为密码作证。
func RequireProof(purpose string) gin.HandlerFunc {
	return func(c *gin.Context) {
		token := c.GetHeader(ProofHeader)
		if token != "" {
			sum := sha256.Sum256([]byte(token))
			hash := hex.EncodeToString(sum[:])
			db := runtime.Orm().WithContext(c.Request.Context())
			var flow models.AuthFlow
			err := db.Where("token_hash = ? AND kind = ? AND purpose = ? AND account_id = ? AND expires_at > ?",
				hash, "proof", purpose, user.GetUserId(c), time.Now().Unix()).First(&flow).Error
			if err == nil {
				// 顺手回收本人已过期的流：窗口模型不再即时消费行，过期
				// 残留由下一次校验清扫，表不会无限增长。
				db.Where("account_id = ? AND kind = ? AND expires_at <= ?",
					user.GetUserId(c), "proof", time.Now().Unix()).Delete(&models.AuthFlow{})
				c.Next()
				return
			}
		}
		c.AbortWithStatusJSON(http.StatusOK, gin.H{"code": 403, "msg": errNoProof.Error(), "status": "error"})
	}
}

// RequireProofUnlessSupplier is RequireProof with the supplier exemption:
// the workspace's own accounts skip the second password check for the
// actions they perform on their own channels (上号/改Key) — their session
// already authenticated them, and the proof would ask the same password
// again. Admins keep the full proof flow.
func RequireProofUnlessSupplier(purpose string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if supplier, err := IsSupplier(c, user.GetUserId(c)); err == nil && supplier {
			c.Next()
			return
		}
		RequireProof(purpose)(c)
	}
}

// IssueProof checks the caller's password and hands out a proof for purpose,
// valid for the session window (runtime Tune). The password check re-uses
// the framework's hash compare; a wrong password is audited without saying
// whose. Repeated wrong passwords lock the caller out for a while — the
// compare is bcrypt, and online guessing must not get unlimited tries at it.
func IssueProof(ctx context.Context, callerID int, password, purpose string) (string, error) {
	if msg, locked := proofLocked(callerID); locked {
		return "", errors.New(msg)
	}
	if !checkSysUserPassword(callerID, password) {
		proofFail(callerID)
		_ = audit.Write(ctx, runtime.Orm(), audit.Record{ActorID: callerID, Action: "auth.proof",
			Target: "proof", TargetID: purpose, Success: false, Detail: audit.Detail{"error": "密码不正确"}})
		return "", errors.New("密码不正确")
	}
	proofReset(callerID)
	token := newToken()
	sum := sha256.Sum256([]byte(token))
	now := time.Now().Unix()
	flow := models.AuthFlow{TokenHash: hex.EncodeToString(sum[:]), Kind: "proof", AccountID: callerID,
		Purpose: purpose, ExpiresAt: now + int64(runtime.Tune().ProofTTL.Seconds()), CreatedAt: now}
	if err := runtime.Orm().Create(&flow).Error; err != nil {
		return "", err
	}
	return token, nil
}

// Proof issuance is rate limited in memory: proofMaxFails wrong passwords
// within proofFailWindow lock proofLockoutFor long. A multi-replica deploy
// widens the window per replica; the audit log stays the durable record.
const (
	proofMaxFails   = 5
	proofFailWindow = 15 * time.Minute
	proofLockoutFor = 15 * time.Minute
	proofLockMsg    = "验证失败次数过多，请稍后再试"
)

type proofFails struct {
	count int
	last  time.Time // last failure, for the sliding window
	until time.Time // locked until; zero when not locked
}

var proofState = struct {
	sync.Mutex
	m map[int]*proofFails
}{m: map[int]*proofFails{}}

// proofLocked says whether caller is locked out, sweeping old entries
// opportunistically so the map cannot grow without bound.
func proofLocked(callerID int) (string, bool) {
	proofState.Lock()
	defer proofState.Unlock()
	if len(proofState.m) > 4096 {
		now := time.Now()
		for id, st := range proofState.m {
			if now.Sub(st.last) > proofFailWindow && !st.until.After(now) {
				delete(proofState.m, id)
			}
		}
	}
	st := proofState.m[callerID]
	if st != nil && st.until.After(time.Now()) {
		return proofLockMsg, true
	}
	return "", false
}

func proofFail(callerID int) {
	proofState.Lock()
	defer proofState.Unlock()
	st := proofState.m[callerID]
	now := time.Now()
	if st == nil || now.Sub(st.last) > proofFailWindow {
		st = &proofFails{}
		proofState.m[callerID] = st
	}
	st.count, st.last = st.count+1, now
	if st.count >= proofMaxFails {
		st.until = now.Add(proofLockoutFor)
	}
}

func proofReset(callerID int) {
	proofState.Lock()
	defer proofState.Unlock()
	delete(proofState.m, callerID)
}

// checkSysUserPassword verifies the sys_user's bcrypt hash the way the
// framework's login does.
func checkSysUserPassword(id int, password string) bool {
	var row struct{ Password string }
	if err := runtime.Orm().Raw("SELECT password FROM sys_user WHERE user_id = ? AND status = '2'", id).Scan(&row).Error; err != nil {
		return false
	}
	return compareHashAndPassword(row.Password, password)
}

// newToken is the one-time proof handed out: 32 random bytes, hex.
func newToken() string {
	b := make([]byte, 32)
	rand.Read(b) // never fails: crypto/rand crashes instead
	return hex.EncodeToString(b)
}

// compareHashAndPassword is the framework's bcrypt check (the login's).
func compareHashAndPassword(hash, password string) bool {
	ok, err := pkg.CompareHashAndPassword(hash, password)
	return err == nil && ok
}
