package user

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"aliang.one/nursorgate/common/cache"
	"aliang.one/nursorgate/common/logger"
	"aliang.one/nursorgate/processor/config"
)

const authSessionDBPathEnv = "ALIANG_AUTH_SESSION_DB"

// UserInfo is the locally persisted official-website session snapshot. Both
// token fields are local session credentials; upstream sub2api tokens never
// leave the official-website broker.
type UserInfo struct {
	AccessToken    string    `json:"access_token"`
	RefreshToken   string    `json:"refresh_token"`
	TokenType      string    `json:"token_type,omitempty"`
	ExpiresIn      int       `json:"expires_in,omitempty"`
	ID             int64     `json:"id,omitempty"`
	Email          string    `json:"email,omitempty"`
	Username       string    `json:"username,omitempty"`
	Role           string    `json:"role,omitempty"`
	Balance        float64   `json:"balance,omitempty"`
	Concurrency    int       `json:"concurrency,omitempty"`
	Status         string    `json:"status,omitempty"`
	AllowedGroups  []int64   `json:"allowed_groups,omitempty"`
	CreatedAt      string    `json:"created_at,omitempty"`
	ProfileUpdated string    `json:"profile_updated_at,omitempty"`
	UpdatedAt      time.Time `json:"updated_at"`
}

var (
	userInfoMutex     sync.RWMutex
	currentUserInfo   *UserInfo
	authSessionDBMu   sync.Mutex
	authSessionDBOnce sync.Once
	authSessionDB     *gorm.DB
	authSessionDBErr  error
)

const (
	authTokenRecordID   = 1
	authProfileRecordID = 1
)

type authTokenRecord struct {
	ID           uint   `gorm:"primaryKey"`
	AccessToken  string `gorm:"type:text;not null"`
	RefreshToken string `gorm:"type:text"`
	TokenType    string `gorm:"type:varchar(32)"`
	ExpiresIn    int    `gorm:"not null;default:0"`
	// AnchorAt 续期计时锚=服务端最近一次签发/续期会话的时刻。字段名刻意避开
	// gorm 的 UpdatedAt 自动时间戳:此前任何落库(哪怕只是同步 profile)都会把
	// 锚盖成 now,重启后 LoadUserInfo 读回被污染的锚,续期窗口被推到服务端死线
	// 之后(2026-11-12 登出事故的另一半机理)。列名保持 updated_at,零迁移。
	AnchorAt time.Time `gorm:"column:updated_at;not null"`
}

func (authTokenRecord) TableName() string {
	return "sub2api_auth_tokens"
}

type authProfileRecord struct {
	ID                uint    `gorm:"primaryKey"`
	UserID            int64   `gorm:"not null;default:0;index"`
	Email             string  `gorm:"type:varchar(255);index"`
	Username          string  `gorm:"type:varchar(255)"`
	Role              string  `gorm:"type:varchar(64)"`
	Balance           float64 `gorm:"not null;default:0"`
	Concurrency       int     `gorm:"not null;default:0"`
	Status            string  `gorm:"type:varchar(64);index"`
	AllowedGroupsJSON string  `gorm:"column:allowed_groups_json;type:text"`
	RemoteCreatedAt   string  `gorm:"column:remote_created_at;type:varchar(64)"`
	RemoteUpdatedAt   string  `gorm:"column:remote_updated_at;type:varchar(64)"`
	// AnchorAt 同 authTokenRecord:避开 gorm 自动戳,列名保持 updated_at。
	AnchorAt time.Time `gorm:"column:updated_at;not null"`
}

func (authProfileRecord) TableName() string {
	return "sub2api_user_profiles"
}

// GetAuthSessionDBPath returns the canonical shared SQLite data file path.
//
// Sharing model: auth (the user JWT) is a USER identity, and there is exactly
// one auth truth — this file — read live by whoever needs it. The agent does
// NOT persist a competing auth verdict (no auth_expired/login_required terminal
// state in agent_state.json); it derives its registration/connection health
// live from the device_token + WS liveness, and uses the JWT forwarded by the
// dashboard process for register/sync. So even where two processes don't share
// this file, agent correctness no longer depends on reading it.
//
// Path resolution follows ALIANG_DATA_DIR via ResolveStateDir: interactive
// processes (tray/start, and the user-agent child which unsets ALIANG_DATA_DIR)
// resolve to ~/.aliang/aliang.data — shared. A root daemon (core on Linux,
// which sets ALIANG_DATA_DIR=CoreDataDir) resolves to the system data dir,
// which a user-context child cannot read. Closing that gap means running login
// in the user context (not root core) — a process-ownership decision, NOT a
// path-pinning change (pinning the path alone would not help across the
// root/user boundary and risks orphaning existing sessions). On macOS the
// dashboard already runs in user context, so the file is shared there.
func GetAuthSessionDBPath() (string, error) {
	if path := strings.TrimSpace(os.Getenv(authSessionDBPathEnv)); path != "" {
		return filepath.Clean(path), nil
	}
	return cache.GetUnifiedDataDBPath()
}

// InitializeAuthPersistence ensures the shared auth tables exist.
func InitializeAuthPersistence() error {
	_, err := getAuthSessionDB()
	return err
}

// SaveUserInfo persists the current Sub2API session snapshot.
//
// ⚠️ 锚点纪律(2026-11-12 Mac 登出事故的根因):UpdatedAt 是续期计时锚
// (isTokenExpired:UpdatedAt+ExpiresIn-2h lead),语义=「服务端最近一次签发/
// 续期会话的时刻」。本函数绝不替调用方改写它——凡不代表服务端延期的本地保存
// (改资料、同步 profile、落库快照)一旦把锚点拨到 now,续期窗口就被推到服务端
// 死线之后,ticker 按被污染的锚点「准点」触发、撞零宽限 401 → 粘性登出。
// 只有 login/refresh/扫码等真·服务端签发路径才允许显式 UpdatedAt=now。
func SaveUserInfo(info *UserInfo) error {
	if info == nil {
		return fmt.Errorf("user info cannot be nil")
	}

	// 内存优先 — 运行时正确性依赖此顺序
	userInfoMutex.Lock()
	copyInfo := *info
	currentUserInfo = &copyInfo
	userInfoMutex.Unlock()

	// SQLite 尽力写入，失败不影响内存
	if err := saveUserInfoToSQLite(info); err != nil {
		logger.Warn(fmt.Sprintf("Failed to persist user info to sqlite (memory is up-to-date): %v", err))
		return nil
	}

	logger.Debug("User info saved successfully (memory + sqlite)")
	return nil
}

// LoadUserInfo loads the current Sub2API session snapshot from aliang.db.
func LoadUserInfo() (*UserInfo, error) {
	if err := InitializeAuthPersistence(); err != nil {
		return nil, err
	}

	sqliteInfo, err := loadUserInfoFromSQLite()
	if err != nil {
		return nil, fmt.Errorf("failed to load user info from sqlite: %w", err)
	}

	userInfoMutex.Lock()
	copyInfo := *sqliteInfo
	currentUserInfo = &copyInfo
	userInfoMutex.Unlock()

	return sqliteInfo, nil
}

// UpdateUserInfo updates the local user snapshot.
func UpdateUserInfo(info *UserInfo) error {
	return SaveUserInfo(info)
}

// DeleteUserInfo deletes all persisted auth session data from aliang.db.
func DeleteUserInfo() error {
	if err := deleteUserInfoFromSQLite(); err != nil {
		return err
	}

	userInfoMutex.Lock()
	currentUserInfo = nil
	userInfoMutex.Unlock()

	return nil
}

// HasPersistedUserInfo reports whether a local auth session exists in aliang.db.
func HasPersistedUserInfo() (bool, error) {
	db, err := getAuthSessionDB()
	if err != nil {
		return false, err
	}

	var count int64
	if err := db.Model(&authTokenRecord{}).Where("id = ?", authTokenRecordID).Count(&count).Error; err != nil {
		return false, err
	}

	return count > 0, nil
}

func getAuthSessionDB() (*gorm.DB, error) {
	authSessionDBMu.Lock()
	defer authSessionDBMu.Unlock()

	authSessionDBOnce.Do(func() {
		dbPath, err := GetAuthSessionDBPath()
		if err != nil {
			authSessionDBErr = err
			return
		}

		if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
			authSessionDBErr = fmt.Errorf("failed to create auth session db directory: %w", err)
			return
		}

		// 与 usage/共享库一致，写锁等待防 SQLITE_BUSY。Logger 静默与 usage/
		// 同款:gorm 默认 logger 在 SQL 出错时会连 bind 变量整条打出,而本库
		// 的 Create/Update 变量里是 api_key/access_token 明文(对抗检查坐实
		// 的泄露面)——错误已由调用方各自 Warn,这里不再重复打印。
		db, err := gorm.Open(sqlite.Open(dbPath+"?_busy_timeout=5000"), &gorm.Config{
			Logger: gormlogger.Default.LogMode(gormlogger.Silent),
		})
		if err != nil {
			authSessionDBErr = fmt.Errorf("failed to open sqlite database: %w", err)
			return
		}

		// LLM endpoint 两表(56432 多 endpoint 聚合路由)同库搭车迁移:单库
		// 单句柄纪律下,新表统一在这里建,storage 层只拿句柄不建表。
		if err := db.AutoMigrate(&authTokenRecord{}, &authProfileRecord{},
			&config.LLMEndpoint{}, &config.EndpointGroupPolicy{}); err != nil {
			authSessionDBErr = fmt.Errorf("failed to migrate auth session tables: %w", err)
			return
		}

		authSessionDB = db
	})

	return authSessionDB, authSessionDBErr
}

// SharedAuthSessionDB 把共享句柄导给同进程其他 processor 包(endpoint store
// 等):单库单句柄纪律下,外部不能二次打开 aliang.data,也不能自己建表——
// 触发本单例时迁移已带出全部表。包内仍走未导出的 getAuthSessionDB。
func SharedAuthSessionDB() (*gorm.DB, error) {
	return getAuthSessionDB()
}

func saveUserInfoToSQLite(info *UserInfo) error {
	db, err := getAuthSessionDB()
	if err != nil {
		return err
	}
	return saveUserInfoWithDB(db, info)
}

func saveUserInfoWithDB(db *gorm.DB, info *UserInfo) error {
	allowedGroupsJSON, err := json.Marshal(info.AllowedGroups)
	if err != nil {
		return fmt.Errorf("failed to marshal allowed groups: %w", err)
	}

	token := authTokenRecord{
		ID:           authTokenRecordID,
		AccessToken:  info.AccessToken,
		RefreshToken: info.RefreshToken,
		TokenType:    info.TokenType,
		ExpiresIn:    info.ExpiresIn,
		AnchorAt:     info.UpdatedAt,
	}

	profile := authProfileRecord{
		ID:                authProfileRecordID,
		UserID:            info.ID,
		Email:             info.Email,
		Username:          info.Username,
		Role:              info.Role,
		Balance:           info.Balance,
		Concurrency:       info.Concurrency,
		Status:            info.Status,
		AllowedGroupsJSON: string(allowedGroupsJSON),
		RemoteCreatedAt:   info.CreatedAt,
		RemoteUpdatedAt:   info.ProfileUpdated,
		AnchorAt:          info.UpdatedAt,
	}

	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&token).Error; err != nil {
			return err
		}
		if err := tx.Save(&profile).Error; err != nil {
			return err
		}
		return nil
	})
}

func loadUserInfoFromSQLite() (*UserInfo, error) {
	db, err := getAuthSessionDB()
	if err != nil {
		return nil, err
	}

	var token authTokenRecord
	if err := db.First(&token, "id = ?", authTokenRecordID).Error; err != nil {
		return nil, err
	}

	var profile authProfileRecord
	if err := db.First(&profile, "id = ?", authProfileRecordID).Error; err != nil && err != gorm.ErrRecordNotFound {
		return nil, err
	}

	var allowedGroups []int64
	if profile.AllowedGroupsJSON != "" {
		if err := json.Unmarshal([]byte(profile.AllowedGroupsJSON), &allowedGroups); err != nil {
			return nil, fmt.Errorf("failed to unmarshal allowed groups: %w", err)
		}
	}

	info := &UserInfo{
		AccessToken:    token.AccessToken,
		RefreshToken:   token.RefreshToken,
		TokenType:      token.TokenType,
		ExpiresIn:      token.ExpiresIn,
		ID:             profile.UserID,
		Email:          profile.Email,
		Username:       profile.Username,
		Role:           profile.Role,
		Balance:        profile.Balance,
		Concurrency:    profile.Concurrency,
		Status:         profile.Status,
		AllowedGroups:  allowedGroups,
		CreatedAt:      profile.RemoteCreatedAt,
		ProfileUpdated: profile.RemoteUpdatedAt,
		UpdatedAt:      token.AnchorAt,
	}

	if info.UpdatedAt.IsZero() {
		info.UpdatedAt = profile.AnchorAt
	}

	return info, nil
}

func deleteUserInfoFromSQLite() error {
	db, err := getAuthSessionDB()
	if err != nil {
		return err
	}

	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Delete(&authTokenRecord{}, "id = ?", authTokenRecordID).Error; err != nil {
			return fmt.Errorf("failed to delete auth token record: %w", err)
		}
		if err := tx.Delete(&authProfileRecord{}, "id = ?", authProfileRecordID).Error; err != nil {
			return fmt.Errorf("failed to delete auth profile record: %w", err)
		}
		return nil
	})
}

// GetCurrentUserInfo returns a copy of the currently loaded user info.
func GetCurrentUserInfo() *UserInfo {
	userInfoMutex.RLock()
	defer userInfoMutex.RUnlock()
	if currentUserInfo == nil {
		return nil
	}
	info := *currentUserInfo
	return &info
}

// SetCurrentUserInfo sets the in-memory user session.
func SetCurrentUserInfo(info *UserInfo) {
	userInfoMutex.Lock()
	defer userInfoMutex.Unlock()
	if info == nil {
		currentUserInfo = nil
		return
	}
	copyInfo := *info
	currentUserInfo = &copyInfo
}

// ResetAuthPersistenceForTest resets auth persistence singletons for isolated tests.
func ResetAuthPersistenceForTest() {
	sessionOwnerProcess.Store(true)

	userInfoMutex.Lock()
	currentUserInfo = nil
	userInfoMutex.Unlock()

	// A refresh/recovery goroutine may still be initializing the test database.
	// Replacing sync.Once concurrently with Once.Do corrupts its internal mutex.
	authSessionDBMu.Lock()
	if authSessionDB != nil {
		if sqlDB, err := authSessionDB.DB(); err == nil {
			_ = sqlDB.Close()
		}
	}
	authSessionDB = nil
	authSessionDBErr = nil
	authSessionDBOnce = sync.Once{}
	authSessionDBMu.Unlock()
	cache.ResetCacheDirForTest()
}
