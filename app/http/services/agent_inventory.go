package services

import (
	"bufio"
	"bytes"
	"crypto/sha1"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"aliang.one/nursorgate/app/http/models"
	"aliang.one/nursorgate/common/cache"
	"aliang.one/nursorgate/common/logger"
	"aliang.one/nursorgate/internal/tccguard"
)

const (
	agentVibeTranscriptMaxMessages     = 24
	agentVibeDetailDefaultPageLimit    = 40
	agentVibeDetailMaxPageLimit        = 100
	agentVibeTranscriptMaxContentRunes = 4000
	// codex session_index.jsonl 自 0.172.0 起停更(只剩存量 320+ 行),行上限
	// 必须容得下全部存量;新会话活性走 rollout 文件面(见 codexStatusFreshnessWindow)。
	agentVibeIndexMaxLines             = 400
	agentVibeIndexMaxBytes             = 2 * 1024 * 1024
	// 16MB：单条 jsonl 行的解析上限。CC 会把超大 tool_result（读大文件/长命
	// 令输出）写成单行 >1MB 的记录（2026-09-27 liang-dev 会话 3d06bb04 事故：
	// 1.1MB 行让旧 Scanner 静默中止，其后 316 条真实消息永久不可见），正常
	// 大小量级必须照常解析；这个上限只挡病态行——跳过并告警，绝不中断扫描。
	agentVibeJSONLMaxLineBytes        = 16 * 1024 * 1024
	// 清单条数硬顶。200 是 init(2026-08-15)时代的防御值,当时全盘会话远小于
	// 200 从未咬人;2026-11-26 实测单机磁盘 claude 索引 226 entries + codex 索引
	// 320 行,200 闸开始真实吃数据(手机「会话列表不完整」根因)。600 覆盖本机
	// 全量并留余量;流量代价实测每条约 800B,WS hello 60s 周期下 600 条 ≈
	// +40MB/h(活跃机),远低于 8MiB 帧上限。两处截断(collect/overlay)共用
	// truncateAgentVibeSessionsFair,禁止绕开它直切前缀。
	// 时间窗(2026-11-26 拍板):清单只收最近窗口内有活动的会话——时间窗是
	// 产品语义(太老的历史对话不必同步到网上),agentVibeSummaryMaxSessions 由此
	// 降级为窗口内洪峰的兜底。窗口过滤挂在 collectAgentVibeSessions 唯一咽喉,
	// 跑在各源时间戳修正之后(claude=转录消息钟,codex=:754 修正后的 rollout
	// mtime),resumed 老会话靠修正自动回窗;活跃 run 由 overlay 豁免(正在发生
	// 压倒窗口)。解析不出时间=不能证明近期,按窗口语义出局。
	// 实测收益(2026-11-26 本机,15d 档):推送 600→~145 条/hello(-75% 出向
	// 流量),codex 0.172.0 死索引的 283 行陈旧+31 条无时间幽灵自然出清,服务端
	// ai_sessions 单设备增长被「窗口内活跃量」封顶(此前逼近磁盘全量 5000+)。
	// 2026-11-26 用户拍板放宽到 30d:15 天边界在实际使用中偏紧,留翻旧账余量;
	// 窗口测试的时间一律相对本常量构造,调值不再破测。
	agentVibeRecentWindow             = 30 * 24 * time.Hour
	agentVibeSummaryMaxSessions       = 600
	agentVibeSessionFileScanLimit     = 300
	agentVibeDetailCandidateFileLimit = 24
	agentRecentFileWalkMaxEntries     = 6000
	agentRecentFileWalkMaxDuration    = 500 * time.Millisecond
)

type agentRecentFileCandidate struct {
	path    string
	modTime time.Time
}

type agentVibeSessionReadOptions struct {
	Limit           int
	BeforeMessageID string
	BeforeTimestamp string
	IncludePageMeta bool
	// ScanDirs, when non-empty, filters sessions early: a session whose project
	// path is not under any of these directories is dropped before its transcript
	// is read. Empty/nil = no filtering (current behavior).
	ScanDirs []string
	// MaxLineBytes caps one jsonl line before it is skipped instead of parsed.
	// 0 = agentVibeJSONLMaxLineBytes. Test hook: shrink it to exercise the
	// skip path without multi-megabyte fixtures.
	MaxLineBytes int
}

// agentVibeParseCacheMaxEntries bounds the per-file parse cache; on overflow it
// is cleared wholesale（下一次扫描只回填当前候选集，自愈）。
const agentVibeParseCacheMaxEntries = 1024

type agentVibeParseCacheEntry struct {
	size               int64
	modTime            time.Time
	session            models.AgentVibeSession
	updatedAtFromMtime bool
}

// agentVibeParseCache 按 (path, scanDirs, limit) → (size, mtime) 缓存摘要级
// 解析结果。转录 jsonl 只追加不回写，同 size+mtime 即视为同内容。仪表盘
// 请求、周期 hello、执行守卫会并发反复触发同一份全量扫描（liang-dev 实测
// 冷扫描 30s+、agent 进程 CPU 常驻 ~120%），缓存让稳态下只有真正变化的
// 文件付出解析成本。读取一律返回深拷贝：调用方（rename 叠加、
// DisplayMessageCount 回灌、freshness patch）会原地改写 session，绝不能污染
// 缓存。
var agentVibeParseCache = struct {
	mu      sync.Mutex
	entries map[string]agentVibeParseCacheEntry
}{entries: make(map[string]agentVibeParseCacheEntry)}

func agentVibeParseCacheKey(path string, scanDirs []string, limit int) string {
	if len(scanDirs) == 0 {
		return fmt.Sprintf("%s|%d", path, limit)
	}
	return fmt.Sprintf("%s|%d|%s", path, limit, strings.Join(scanDirs, "\x00"))
}

func agentVibeParseCacheLookup(key string, size int64, modTime time.Time) (agentVibeParseCacheEntry, bool) {
	agentVibeParseCache.mu.Lock()
	defer agentVibeParseCache.mu.Unlock()
	entry, ok := agentVibeParseCache.entries[key]
	if !ok || entry.size != size || !entry.modTime.Equal(modTime) {
		return agentVibeParseCacheEntry{}, false
	}
	entry.session = cloneAgentVibeSessionSummary(entry.session)
	return entry, true
}

func agentVibeParseCacheStore(key string, size int64, modTime time.Time, session models.AgentVibeSession, updatedAtFromMtime bool) {
	agentVibeParseCache.mu.Lock()
	defer agentVibeParseCache.mu.Unlock()
	if len(agentVibeParseCache.entries) >= agentVibeParseCacheMaxEntries {
		agentVibeParseCache.entries = make(map[string]agentVibeParseCacheEntry)
	}
	agentVibeParseCache.entries[key] = agentVibeParseCacheEntry{
		size:               size,
		modTime:            modTime,
		session:            cloneAgentVibeSessionSummary(session),
		updatedAtFromMtime: updatedAtFromMtime,
	}
}

// cloneAgentVibeSessionSummary 深拷贝摘要里所有可变引用字段
// （DisplayMessageCount 指针、Transcript/TranscriptPage 切片）。
func cloneAgentVibeSessionSummary(session models.AgentVibeSession) models.AgentVibeSession {
	out := session
	if session.DisplayMessageCount != nil {
		count := *session.DisplayMessageCount
		out.DisplayMessageCount = &count
	}
	if session.Transcript != nil {
		out.Transcript = append([]models.AgentVibeMessage(nil), session.Transcript...)
	}
	if session.TranscriptPage != nil {
		page := *session.TranscriptPage
		out.TranscriptPage = &page
	}
	return out
}

// readAgentVibeClaudeSummary 供摘要扫描读取单个 Claude 转录；
// (size, mtime) 未变时直接命中缓存，跳过整文件解析。
func readAgentVibeClaudeSummary(path string, scanDirs []string) (models.AgentVibeSession, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return models.AgentVibeSession{}, false
	}
	key := agentVibeParseCacheKey(path, scanDirs, agentVibeTranscriptMaxMessages)
	if entry, ok := agentVibeParseCacheLookup(key, info.Size(), info.ModTime()); ok {
		return entry.session, entry.updatedAtFromMtime
	}
	session, updatedAtFromMtime := readClaudeSessionMetaWithOptions(path, agentVibeSessionReadOptions{Limit: agentVibeTranscriptMaxMessages, ScanDirs: scanDirs})
	agentVibeParseCacheStore(key, info.Size(), info.ModTime(), session, updatedAtFromMtime)
	return session, updatedAtFromMtime
}

// readAgentVibeCodexSummary 同上，服务 Codex rollout 的摘要扫描。
func readAgentVibeCodexSummary(path string, scanDirs []string) models.AgentVibeSession {
	info, err := os.Stat(path)
	if err != nil {
		return models.AgentVibeSession{}
	}
	key := agentVibeParseCacheKey(path, scanDirs, agentVibeTranscriptMaxMessages)
	if entry, ok := agentVibeParseCacheLookup(key, info.Size(), info.ModTime()); ok {
		return entry.session
	}
	session := readCodexSessionMetaWithOptions(path, agentVibeSessionReadOptions{Limit: agentVibeTranscriptMaxMessages, ScanDirs: scanDirs})
	agentVibeParseCacheStore(key, info.Size(), info.ModTime(), session, false)
	return session
}

type agentVibeTranscriptWindow struct {
	limit           int
	beforeMessageID string
	beforeTimestamp string
	foundBefore     bool
	messages        []models.AgentVibeMessage
}

type agentSyncSnapshot struct {
	DeviceName            string                    `json:"device_name"`
	Platform              string                    `json:"platform"`
	AgentVersion          string                    `json:"agent_version"`
	Host                  string                    `json:"host,omitempty"`
	Capabilities          []string                  `json:"capabilities"`
	Tools                 []models.AgentTool        `json:"tools"`
	History               []models.AgentHistoryRoot `json:"history"`
	Projects              []models.AgentProject     `json:"projects"`
	VibeSessions          []models.AgentVibeSession `json:"vibe_sessions"`
	AuthorizedDirectories []string                  `json:"authorized_directories,omitempty"`
	CollectedAt           string                    `json:"collected_at"`
}

func collectAgentSyncSnapshot(scanDirs []string) agentSyncSnapshot {
	history := collectAgentHistoryRoots()
	vibeSessions := collectAgentVibeSessions(scanDirs)
	projects := collectAgentProjects(vibeSessions)
	authorizedDirectories := agentProjectPaths(projects)
	setAgentAuthorizedExecutionDirectoriesCache(authorizedDirectories)

	return agentSyncSnapshot{
		DeviceName:            defaultAgentDeviceName(),
		Platform:              agentPlatform(),
		AgentVersion:          agentVersion(),
		Host:                  defaultAgentDeviceName(),
		Capabilities:          agentCapabilities(),
		Tools:                 detectAgentTools(),
		History:               history,
		Projects:              projects,
		VibeSessions:          summarizeAgentVibeSessions(vibeSessions),
		AuthorizedDirectories: authorizedDirectories,
		CollectedAt:           time.Now().UTC().Format(time.RFC3339),
	}
}

func overlayActiveAgentVibeSessions(snapshot agentSyncSnapshot, active []models.AgentVibeSession, scanDirs []string) agentSyncSnapshot {
	if len(active) == 0 {
		return snapshot
	}
	sessions := make([]models.AgentVibeSession, 0, len(snapshot.VibeSessions)+len(active))
	byID := make(map[string]int, len(snapshot.VibeSessions)+len(active))
	for _, session := range snapshot.VibeSessions {
		idx := len(sessions)
		sessions = append(sessions, session)
		if id := strings.TrimSpace(session.ID); id != "" {
			byID[id] = idx
		}
	}
	projects := append([]models.AgentProject(nil), snapshot.Projects...)
	for _, session := range active {
		session = normalizeActiveAgentVibeSession(session)
		if session.ID == "" {
			continue
		}
		if len(scanDirs) > 0 && session.ProjectPath != "" && !pathUnderAnyScanDir(session.ProjectPath, scanDirs) {
			continue
		}
		if idx, ok := byID[session.ID]; ok {
			sessions[idx] = mergeActiveAgentVibeSession(sessions[idx], session)
		} else {
			byID[session.ID] = len(sessions)
			sessions = append(sessions, session)
		}
		projects = upsertActiveAgentProject(projects, session)
	}
	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].UpdatedAt > sessions[j].UpdatedAt
	})
	sessions = truncateAgentVibeSessionsFair(sessions, agentVibeSummaryMaxSessions)
	sort.Slice(projects, func(i, j int) bool {
		return projects[i].LastActiveAt > projects[j].LastActiveAt
	})
	snapshot.VibeSessions = summarizeAgentVibeSessions(sessions)
	snapshot.Projects = projects
	snapshot.AuthorizedDirectories = agentProjectPaths(projects)
	setAgentAuthorizedExecutionDirectoriesCache(snapshot.AuthorizedDirectories)
	return snapshot
}

func normalizeActiveAgentVibeSession(session models.AgentVibeSession) models.AgentVibeSession {
	session.ID = strings.TrimSpace(session.ID)
	session.Provider = strings.ToLower(strings.TrimSpace(firstNonEmpty(session.Provider, "auto")))
	session.Tool = strings.ToLower(strings.TrimSpace(firstNonEmpty(session.Tool, session.Provider)))
	session.ProjectPath = cleanAgentProjectPath(session.ProjectPath)
	session.Title = truncateAgentText(session.Title, 200)
	session.Summary = truncateAgentText(session.Summary, 500)
	session.Mode = strings.TrimSpace(firstNonEmpty(session.Mode, "vibe"))
	// idle(create-only)会话的状态由上游置定,不得抹成 running(2026-11-07 S1)。
	if session.Status == "" {
		session.Status = "running"
	}
	session.Model = strings.TrimSpace(session.Model)
	session.CreatedAt = normalizeAgentTime(session.CreatedAt)
	session.UpdatedAt = normalizeAgentTime(firstNonEmpty(session.UpdatedAt, time.Now().UTC().Format(time.RFC3339)))
	session.Transcript = nil
	session.TranscriptPage = nil
	if !isSafeAgentProjectPath(session.ProjectPath) {
		session.ProjectPath = ""
	}
	return session
}

func mergeActiveAgentVibeSession(existing models.AgentVibeSession, active models.AgentVibeSession) models.AgentVibeSession {
	active.Title = firstNonEmpty(active.Title, existing.Title)
	active.Summary = firstNonEmpty(active.Summary, existing.Summary)
	active.ProjectPath = firstNonEmpty(active.ProjectPath, existing.ProjectPath)
	active.Branch = firstNonEmpty(active.Branch, existing.Branch)
	active.Model = firstNonEmpty(active.Model, existing.Model)
	active.CreatedAt = firstNonEmpty(active.CreatedAt, existing.CreatedAt)
	if active.MessageCount == 0 {
		active.MessageCount = existing.MessageCount
	}
	// 显示计数是"可渲染消息数",活跃快照通常不携带,回落到既有值,避免一次
	// 活跃合并把已知的 0(残壳)抹成 nil(未知)。
	if active.DisplayMessageCount == nil {
		active.DisplayMessageCount = existing.DisplayMessageCount
	}
	return active
}

// propagateDisplayMessageCount copies a walked transcript reader's renderable-
// message count onto the index-built entry with the same ID. The index pass
// only knows MessageCount (command/artifact rows included) and leaves the
// display field nil; without this backfill the server would still mistake a
// husk for a session with history.
func propagateDisplayMessageCount(sessions []models.AgentVibeSession, walked models.AgentVibeSession) {
	if walked.DisplayMessageCount == nil {
		return
	}
	for i := range sessions {
		if sessions[i].ID == walked.ID {
			sessions[i].DisplayMessageCount = walked.DisplayMessageCount
			return
		}
	}
}

func upsertActiveAgentProject(projects []models.AgentProject, session models.AgentVibeSession) []models.AgentProject {
	path := cleanAgentProjectPath(session.ProjectPath)
	if !isSafeAgentProjectPath(path) {
		return projects
	}
	now := firstNonEmpty(session.UpdatedAt, time.Now().UTC().Format(time.RFC3339))
	for i := range projects {
		if cleanAgentProjectPath(projects[i].Path) != path {
			continue
		}
		projects[i].Status = "running"
		if projects[i].LastActiveAt == "" || compareRFC3339(now, projects[i].LastActiveAt) > 0 {
			projects[i].LastActiveAt = now
		}
		if source := firstNonEmpty(session.Tool, session.Provider); source != "" {
			addAgentProjectSource(&projects[i], source)
		}
		enrichAgentProject(&projects[i])
		projects[i].Status = "running"
		return projects
	}
	project := models.AgentProject{
		ID:           stableAgentID("proj", path),
		Name:         agentProjectName(path),
		Path:         path,
		Status:       "running",
		Branch:       session.Branch,
		LastActiveAt: now,
	}
	if source := firstNonEmpty(session.Tool, session.Provider); source != "" {
		addAgentProjectSource(&project, source)
	}
	enrichAgentProject(&project)
	project.Status = "running"
	return append(projects, project)
}

func summarizeAgentVibeSessions(sessions []models.AgentVibeSession) []models.AgentVibeSession {
	summaries := make([]models.AgentVibeSession, 0, len(sessions))
	for _, session := range sessions {
		session.Transcript = nil
		session.TranscriptPage = nil
		// Subagents 同剥离（评审 H2）：读侧组装点被列表与详情共用，但清单
		// /云端同步载荷只该是摘要——每条 ≤64KB 的 result+tools 无声放大带宽，
		// 且 PhoneServer zod 到手即剥、纯浪费。详情契约≠清单契约。
		session.Subagents = nil
		summaries = append(summaries, session)
	}
	return summaries
}

// agentProjectInventoryMax：项目清单条数硬顶（防御性冗余：上游 vibe 会话
// 采样 agentVibeSummaryMaxSessions=200 使项目数实际 ≤200，本闸当前不可达；
// 将来调高会话采样时与服务端 normalize 封顶共同兜底）。超出按最近活跃
// 降序截断。
const agentProjectInventoryMax = 500

func collectAgentProjects(sessions []models.AgentVibeSession) []models.AgentProject {
	byPath := make(map[string]*models.AgentProject)
	for _, session := range sessions {
		path := strings.TrimSpace(session.ProjectPath)
		if !isSafeAgentProjectPath(path) {
			continue
		}
		project := ensureAgentProject(byPath, path)
		if session.Branch != "" && project.Branch == "" {
			project.Branch = session.Branch
		}
		if source := firstNonEmpty(session.Tool, session.Provider); source != "" {
			addAgentProjectSource(project, source)
		}
		if project.LastActiveAt == "" || compareRFC3339(session.UpdatedAt, project.LastActiveAt) > 0 {
			project.LastActiveAt = session.UpdatedAt
		}
	}

	projects := make([]models.AgentProject, 0, len(byPath))
	for _, project := range byPath {
		enrichAgentProject(project)
		projects = append(projects, *project)
	}
	markAgentProjectDirMissing(projects)
	sort.Slice(projects, func(i, j int) bool {
		if projects[i].LastActiveAt != projects[j].LastActiveAt {
			return projects[i].LastActiveAt > projects[j].LastActiveAt
		}
		return projects[i].Path < projects[j].Path // 确定性次级键：并列时截断边界稳定
	})
	if len(projects) > agentProjectInventoryMax {
		projects = projects[:agentProjectInventoryMax]
	}
	return projects
}

// 目录存在性检查的缓存与预算：hello 触发频率高（connect+10s digest 变化
// +60s 周期+服务端轻推），不能每轮对每项目裸 stat——Windows/macOS 上断连
// SMB/NFS 映射盘的单次 os.Stat 可阻塞数秒，会把 hello 拖死。缓存命中同步
// 返回；未缓存路径交给带预算的后台刷新（单飞+500ms 预算），超时剩余路径
// 本轮保持未知、缓存就位后下一轮生效。
const (
	agentProjectDirCacheTTL      = 10 * time.Minute
	agentProjectDirRefreshBudget = 500 * time.Millisecond
	agentProjectDirCacheMax      = 4096
)

type agentProjectDirState struct {
	missing   bool
	known     bool
	checkedAt time.Time
}

var (
	agentProjectDirMu      sync.Mutex
	agentProjectDirCache   = map[string]agentProjectDirState{}
	agentProjectDirRefresh atomic.Bool
)

// markAgentProjectDirMissing 为每个唯一项目路径做 best-effort 存在性标记：
// 已确认消失置 DirMissing=true、已确认存在置 false（显式下发让服务端区分
// 「已探测且正常」与「未探测」），不可安全检查的路径保持 nil。标记不剔除
// ——剔除是服务端/UI 的决定。路径必须先过 tccguard.StatAllowed（绝不
// probe，延续后台采集零 TCC 弹窗纪律）。
func markAgentProjectDirMissing(projects []models.AgentProject) {
	now := time.Now()
	var refresh []string
	agentProjectDirMu.Lock()
	for i := range projects {
		path := projects[i].Path
		if path == "" {
			continue
		}
		if st, ok := agentProjectDirCache[path]; ok && now.Sub(st.checkedAt) < agentProjectDirCacheTTL {
			if st.known {
				missing := st.missing
				projects[i].DirMissing = &missing
			}
			continue
		}
		refresh = append(refresh, path)
	}
	agentProjectDirMu.Unlock()
	if len(refresh) == 0 || !agentProjectDirRefresh.CompareAndSwap(false, true) {
		return
	}
	done := make(chan struct{})
	go func() {
		defer agentProjectDirRefresh.Store(false)
		defer close(done)
		deadline := time.Now().Add(agentProjectDirRefreshBudget)
		for _, path := range refresh {
			if time.Now().After(deadline) {
				return // 剩余路径留待下一轮触发
			}
			missing, known := statAgentProjectDir(path)
			agentProjectDirMu.Lock()
			if len(agentProjectDirCache) >= agentProjectDirCacheMax {
				agentProjectDirCache = make(map[string]agentProjectDirState)
			}
			agentProjectDirCache[path] = agentProjectDirState{missing: missing, known: known, checkedAt: time.Now()}
			agentProjectDirMu.Unlock()
		}
	}()
	select {
	case <-done:
	case <-time.After(agentProjectDirRefreshBudget):
		// 预算耗尽：本轮剩余路径保持未知，刷新 goroutine 继续补缓存，
		// single-flight 保证卡死的 stat 不会叠加多个后台刷新。
	}
	// 刷新完成后从缓存补应用（含预算耗尽时的已完成部分）。
	agentProjectDirMu.Lock()
	for i := range projects {
		if st, ok := agentProjectDirCache[projects[i].Path]; ok && st.known {
			missing := st.missing
			projects[i].DirMissing = &missing
		}
	}
	agentProjectDirMu.Unlock()
}

// statAgentProjectDir 返回 (missing, known)：StatAllowed 拒绝（受保护/
// 无授权/异卷）或非 ErrNotExist 的 stat 错误（断连网络盘、权限等）一律
// known=false 保持未知——只对「确认安全且答案明确」的路径下结论。
func statAgentProjectDir(path string) (missing, known bool) {
	if err := tccguard.StatAllowed(path); err != nil {
		return false, false
	}
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return true, true
		}
		return false, false
	}
	return false, true
}

func agentProjectPaths(projects []models.AgentProject) []string {
	paths := make([]string, 0, len(projects))
	for _, project := range projects {
		if project.Path != "" {
			paths = append(paths, project.Path)
		}
	}
	return paths
}

func ensureAgentProject(byPath map[string]*models.AgentProject, path string) *models.AgentProject {
	path = cleanAgentProjectPath(path)
	if existing := byPath[path]; existing != nil {
		return existing
	}
	project := &models.AgentProject{
		ID:     stableAgentID("proj", path),
		Name:   agentProjectName(path),
		Path:   path,
		Status: "idle",
	}
	byPath[path] = project
	return project
}

func addAgentProjectSource(project *models.AgentProject, source string) {
	source = strings.ToLower(strings.TrimSpace(source))
	if source == "" {
		return
	}
	for _, existing := range project.SourceTools {
		if existing == source {
			return
		}
	}
	project.SourceTools = append(project.SourceTools, source)
	sort.Strings(project.SourceTools)
}

// agentProjectProbe caches the filesystem-derived project facts last obtained
// during a user-initiated action.
type agentProjectProbe struct {
	Description     string
	LastActiveAt    string
	IsGitRepo       bool
	Branch          string
	FileCount       int
	GitChangedCount int
	Language        string
	PackageManager  string
	ProbedAt        time.Time
}

// agentProjectProbeMaxEntries bounds the probe cache; entries are evicted
// oldest-first once the cap is reached.
const agentProjectProbeMaxEntries = 256

var (
	agentProjectProbeMu sync.RWMutex
	agentProjectProbes  = make(map[string]agentProjectProbe)
)

// enrichAgentProject fills defaults and replays cached probe results.
//
// It is intentionally filesystem-free. Background inventory runs on connect,
// every ~60s (inventoryTicker) and on digest changes; probing project folders
// from there triggered macOS "Files & Folders" prompts for projects living in
// Desktop/Documents/Downloads/iCloud — at arbitrary times, with no user
// action to explain them. Live facts are collected by probeAgentProjectStats
// only when the user acts on a project, then replayed here.
func enrichAgentProject(project *models.AgentProject) {
	if project == nil {
		return
	}
	if project.Status == "" {
		project.Status = "idle"
	}
	if project.Name == "" {
		project.Name = agentProjectName(project.Path)
	}
	applyAgentProjectProbe(project)
}

// applyAgentProjectProbe overlays cached probe results onto a project without
// touching the filesystem.
func applyAgentProjectProbe(project *models.AgentProject) {
	if project == nil {
		return
	}
	path := cleanAgentProjectPath(project.Path)
	if path == "" {
		return
	}
	agentProjectProbeMu.RLock()
	probe, ok := agentProjectProbes[path]
	agentProjectProbeMu.RUnlock()
	if !ok {
		return
	}
	if project.Description == "" {
		project.Description = probe.Description
	}
	if project.LastActiveAt == "" {
		project.LastActiveAt = probe.LastActiveAt
	}
	if probe.IsGitRepo {
		project.IsGitRepo = true
		if project.Branch == "" {
			project.Branch = probe.Branch
		}
		if project.FileCount == 0 && probe.FileCount > 0 {
			project.FileCount = probe.FileCount
		}
		project.GitChangedCount = probe.GitChangedCount
	}
	if project.Language == "" {
		project.Language = probe.Language
	}
	if project.PackageManager == "" {
		project.PackageManager = probe.PackageManager
	}
}

// probeAgentProjectStats reads the project directory and records the results in
// the probe cache. Call it only from user-initiated paths (e.g. the user opens
// the project card): this is the only place that may trigger an OS folder
// permission prompt, and it does so while the user is actually asking for that
// project. It reads nothing outside path and never walks the tree.
func probeAgentProjectStats(path string) {
	path = cleanAgentProjectPath(path)
	if path == "" || !isSafeAgentProjectPath(path) {
		return
	}
	probe := agentProjectProbe{ProbedAt: time.Now()}
	if stat, err := os.Stat(path); err == nil && stat.IsDir() {
		probe.Description = "Discovered from local AI coding session history."
		probe.LastActiveAt = stat.ModTime().UTC().Format(time.RFC3339)
	}
	if isDir(filepath.Join(path, ".git")) {
		probe.IsGitRepo = true
		probe.Branch = readGitHeadBranch(path)
		// git ls-files = tracked file count (Files); git status --porcelain
		// lines = uncommitted changes (Changed).
		probe.FileCount = countGitTrackedFiles(path)
		probe.GitChangedCount = countGitChanged(path)
	}
	probe.Language = detectAgentProjectLanguage(path)
	probe.PackageManager = detectAgentPackageManager(path)

	agentProjectProbeMu.Lock()
	if len(agentProjectProbes) >= agentProjectProbeMaxEntries {
		var oldestKey string
		var oldest time.Time
		for key, entry := range agentProjectProbes {
			if oldestKey == "" || entry.ProbedAt.Before(oldest) {
				oldestKey, oldest = key, entry.ProbedAt
			}
		}
		if oldestKey != "" {
			delete(agentProjectProbes, oldestKey)
		}
	}
	agentProjectProbes[path] = probe
	agentProjectProbeMu.Unlock()
}

func collectAgentVibeSessions(scanDirs []string) []models.AgentVibeSession {
	claudeSessions, claudeDropped := collectClaudeVibeSessionsWithStats(scanDirs)
	sessions := append(collectCodexVibeSessions(scanDirs), claudeSessions...)
	sessions = append(sessions, collectAgentCoreVibeSessions(scanDirs)...)
	// 时间窗过滤(唯一咽喉,见 agentVibeRecentWindow 注释):在排序与截断之前。
	cutoff := time.Now().Add(-agentVibeRecentWindow)
	kept := sessions[:0]
	for _, session := range sessions {
		updatedAt, err := time.Parse(time.RFC3339, session.UpdatedAt)
		if err != nil || updatedAt.Before(cutoff) {
			continue
		}
		kept = append(kept, session)
	}
	if droppedOld := len(sessions) - len(kept); droppedOld > 0 {
		// Info 级:窗口出清是常态但「会话去哪了」必须可在生产日志里得到答案
		// (/api/logs 只收 INFO+,Debug 在生产不可见——2026-11-26 验收时定的可观测缺口)。
		// 计数不变不重复说(2026-12-03):收集周期约 20s,相同的 dropped 每轮
		// 刷 Info 是纯噪音;计数变化(落窗/回窗)才报,观测目标不丢。
		if agentVibeWindowDropLogShouldEmit(droppedOld) {
			logger.Info(fmt.Sprintf("[AGENT-INVENTORY] vibe_sessions_window_dropped dropped=%d window_days=%d", droppedOld, int(agentVibeRecentWindow/(24*time.Hour))))
		}
	}
	sessions = kept
	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].UpdatedAt > sessions[j].UpdatedAt
	})
	// 截断唯一出口:与 overlayActiveAgentVibeSessions 共用公平采样。截断一旦
	// 发生必须 WARN——截断静默发生正是「明明处理过怎么还有」反复出现的原因
	// (10-18 WithStats 只做了可观测,dropped 计数仍被调用方 `_` 丢弃)。
	before := len(sessions)
	sessions = truncateAgentVibeSessionsFair(sessions, agentVibeSummaryMaxSessions)
	if dropped := before - len(sessions); dropped > 0 {
		logger.Warn(fmt.Sprintf("[AGENT-INVENTORY] vibe_sessions_truncated kept=%d dropped=%d cap=%d", len(sessions), dropped, agentVibeSummaryMaxSessions))
	}
	if claudeDropped > 0 {
		logger.Warn(fmt.Sprintf("[AGENT-INVENTORY] claude_jsonl_walk_dropped dropped=%d cap=%d", claudeDropped, agentVibeSessionFileScanLimit))
	}
	return sessions
}

// agentVibeWindowDropLogShouldEmit 窗口出清日志的边沿触发:计数相对上次记录
// 发生变化(含首次、归零后再增长)才放行,不变即吞。并发面:collect 单调用点,
// 原子量足够。
var agentVibeWindowDropLogLast atomic.Int32

func agentVibeWindowDropLogShouldEmit(dropped int) bool {
	for {
		last := agentVibeWindowDropLogLast.Load()
		if int32(dropped) == last {
			return false
		}
		if agentVibeWindowDropLogLast.CompareAndSwap(last, int32(dropped)) {
			return true
		}
	}
}

func resetAgentVibeWindowDropLogForTest() {
	agentVibeWindowDropLogLast.Store(-1)
}

// truncateAgentVibeSessionsFair 是清单两处截断(collectAgentVibeSessions 与
// overlayActiveAgentVibeSessions)的唯一出口:在按 UpdatedAt 降序的输入上做
// per-provider 轮询采样,单一 provider 的会话洪峰不能把其它内核整族挤出推送
// 窗口(2026-11-26:codex「出生即 closed+时间戳陈旧」曾系统性沉底,被 200 硬
// 截断整族砍光)。输入不足 limit 原样返回;选中集合重新按 UpdatedAt 降序输出,
// 消费端(服务端排序/手机活跃置顶)不感知采样语义。轮询桶序按各 provider 最新
// 会话的首次出现序,输入有序故完全确定。
func truncateAgentVibeSessionsFair(sessions []models.AgentVibeSession, limit int) []models.AgentVibeSession {
	if limit <= 0 || len(sessions) <= limit {
		return sessions
	}
	buckets := make(map[string][]models.AgentVibeSession)
	order := make([]string, 0, 4)
	for _, session := range sessions {
		provider := session.Provider
		if _, seen := buckets[provider]; !seen {
			order = append(order, provider)
		}
		buckets[provider] = append(buckets[provider], session)
	}
	picked := make([]models.AgentVibeSession, 0, limit)
	for len(picked) < limit {
		progressed := false
		for _, provider := range order {
			bucket := buckets[provider]
			if len(bucket) == 0 {
				continue
			}
			picked = append(picked, bucket[0])
			buckets[provider] = bucket[1:]
			progressed = true
			if len(picked) == limit {
				break
			}
		}
		if !progressed {
			break
		}
	}
	sort.Slice(picked, func(i, j int) bool {
		return picked[i].UpdatedAt > picked[j].UpdatedAt
	})
	return picked
}

func collectCodexVibeSessions(scanDirs []string) []models.AgentVibeSession {
	home := agentHome()
	if home == "" {
		return nil
	}
	indexPath := filepath.Join(home, ".codex", "session_index.jsonl")
	var sessions []models.AgentVibeSession
	for _, line := range readRecentAgentJSONLLines(indexPath, agentVibeIndexMaxLines, agentVibeIndexMaxBytes) {
		var row struct {
			ID         string `json:"id"`
			ThreadName string `json:"thread_name"`
			UpdatedAt  string `json:"updated_at"`
		}
		if err := json.Unmarshal(line, &row); err != nil {
			continue
		}
		if strings.TrimSpace(row.ID) == "" {
			continue
		}
		session := models.AgentVibeSession{
			ID:        "codex_" + row.ID,
			Provider:  "codex",
			Tool:      "codex",
			Title:     truncateAgentText(row.ThreadName, 200),
			Mode:      "vibe",
			Status:    "closed",
			UpdatedAt: normalizeAgentTime(row.UpdatedAt),
		}
		sessions = append(sessions, session)
	}

	sessionFiles := append(
		findRecentCodexSessionFiles(filepath.Join(home, ".codex", "sessions"), agentVibeSessionFileScanLimit),
		findRecentCodexSessionFiles(filepath.Join(home, ".codex", "archived_sessions"), agentVibeSessionFileScanLimit)...,
	)
	metaByID := make(map[string]models.AgentVibeSession)
	// metaFileTime:原生 id → 源 rollout 文件的最新 mtime。codex 无 per-pid 活体
	// 记录,这是唯一可用的活性钟;兼作同 ID 多文件的胜者判定钟。
	metaFileTime := make(map[string]time.Time)
	for _, path := range sessionFiles {
		meta := readAgentVibeCodexSummary(path, scanDirs)
		if meta.ID == "" {
			continue
		}
		fileTime := codexRolloutFileTime(path)
		// 同 ID 双文件(base + resumed 续跑:文件名含旧_新双 ID、session_meta 均
		// 持旧 ID)。walker 按 mtime 新→旧返回,resumed 先到、旧 base 后到,盲覆盖
		// 会把续开内容冲掉(2026-11-26 内容陈旧家族)。文件时间新者胜,旧者整体让位。
		if prevTime, seen := metaFileTime[meta.ID]; seen && !fileTime.After(prevTime) {
			continue
		}
		metaByID[meta.ID] = meta
		metaFileTime[meta.ID] = fileTime
	}
	for i := range sessions {
		sourceID := strings.TrimPrefix(sessions[i].ID, "codex_")
		meta := metaByID[sourceID]
		if meta.ID == "" {
			continue
		}
		sessions[i].ProjectPath = firstNonEmpty(sessions[i].ProjectPath, meta.ProjectPath)
		sessions[i].Branch = firstNonEmpty(sessions[i].Branch, meta.Branch)
		sessions[i].Model = firstNonEmpty(sessions[i].Model, meta.Model)
		// The session index carries title/time only. Preserve the reader's
		// cumulative count even though the transcript itself is capped to the
		// hot window; otherwise every periodic summary reports 24 forever and
		// PhoneServer never learns that the TUI appended more messages.
		sessions[i].MessageCount = meta.MessageCount
		// 索引行只有含工件行的 MessageCount;meta 由 transcript reader 产出,
		// 其 DisplayMessageCount 才是手机可渲染数(残壳为 0)。
		sessions[i].DisplayMessageCount = meta.DisplayMessageCount
		if len(meta.Transcript) > 0 {
			sessions[i].Transcript = meta.Transcript
		}
		sessions[i].CreatedAt = firstNonEmpty(sessions[i].CreatedAt, meta.CreatedAt)
		// 索引时间整体过时(session_index.jsonl 自 0.172.0 停更):取两源更新者。
		// firstNonEmpty 会让陈旧索引时间戳压掉新鲜 rollout mtime——下游 PhoneServer
		// 按 updated_at 喂 lastActiveAt,陈旧值会把进行中的会话推进 10min 静默
		// sweeper 打成 timed out。
		if compareRFC3339(meta.UpdatedAt, sessions[i].UpdatedAt) > 0 {
			sessions[i].UpdatedAt = meta.UpdatedAt
		}
		delete(metaByID, sourceID)
	}
	for _, meta := range metaByID {
		meta.ID = "codex_" + meta.ID
		meta.Status = "closed"
		meta.Mode = "vibe"
		sessions = append(sessions, meta)
	}
	// codex 活性 overlay:codex 无 per-pid 活体记录(~/.codex 没有 ~/.claude/
	// sessions/<pid>.json 的等价物,0.172.x 实证),唯一可用活性钟是 rollout 源
	// 文件 mtime——窗口内视为进行中。与 claude 分支的差异:没有 isPidAlive 门,
	// 写完最后一条即退出的会话会再显 running 至多一个窗口,衰减自封顶(见
	// codexStatusFreshnessWindow 注释)。索引-only 行无源文件、无新鲜度条目,恒
	// closed——0.172.0 停更后的幽灵索引行不会误报。
	now := time.Now()
	for i := range sessions {
		if fileTime, ok := metaFileTime[strings.TrimPrefix(sessions[i].ID, "codex_")]; ok && !fileTime.IsZero() && now.Sub(fileTime) < codexStatusFreshnessWindow {
			sessions[i].Status = "running"
		}
	}
	return applyCodexExternalImportLedger(sessions, home)
}

func findRecentCodexSessionFiles(root string, limit int) []string {
	if limit <= 0 {
		limit = agentVibeSessionFileScanLimit
	}
	candidates := make([]agentRecentFileCandidate, 0, limit)
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry == nil {
			return nil
		}
		if entry.IsDir() {
			if path != root && shouldSkipAgentRecentFileDir(entry.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(entry.Name(), ".jsonl") {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return nil
		}
		logicalTime := codexRolloutFilenameTime(entry.Name())
		if logicalTime.IsZero() {
			logicalTime = info.ModTime()
		}
		addAgentRecentFileCandidate(&candidates, agentRecentFileCandidate{path: path, modTime: logicalTime}, limit)
		return nil
	})
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].modTime.After(candidates[j].modTime)
	})
	files := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		files = append(files, candidate.path)
	}
	return files
}

func codexRolloutFilenameTime(name string) time.Time {
	const prefix = "rollout-"
	name = strings.TrimPrefix(name, prefix)
	if len(name) < len("2006-01-02T15-04-05") || !strings.HasPrefix(name, "20") {
		return time.Time{}
	}
	stamp := name[:len("2006-01-02T15-04-05")]
	stamp = stamp[:13] + ":" + stamp[14:]
	stamp = stamp[:16] + ":" + stamp[17:]
	parsed, err := time.ParseInLocation("2006-01-02T15:04:05", stamp, time.UTC)
	if err != nil {
		return time.Time{}
	}
	return parsed
}

func readCodexSessionMeta(path string) models.AgentVibeSession {
	return readCodexSessionMetaWithLimit(path, agentVibeTranscriptMaxMessages)
}

func readCodexSessionMetaWithLimit(path string, maxMessages int) models.AgentVibeSession {
	return readCodexSessionMetaWithOptions(path, agentVibeSessionReadOptions{Limit: maxMessages})
}

func readCodexSessionMetaWithOptions(path string, options agentVibeSessionReadOptions) models.AgentVibeSession {
	options = normalizeAgentVibeSessionReadOptions(options)
	window := newAgentVibeTranscriptWindow(options)
	var session models.AgentVibeSession
	session.Provider = "codex"
	session.Tool = "codex"
	session.Mode = "vibe"
	session.Status = "closed"
	// 早退（ScanDirs 丢弃）必须整体返回空结构体：session.ID 在过滤点之前可能
	// 已被 session_meta 赋值，不能让循环后处理把它当成有效会话放行。
	discard := false
	maxLineBytes := options.MaxLineBytes
	if maxLineBytes <= 0 {
		maxLineBytes = agentVibeJSONLMaxLineBytes
	}
	// 可渲染消息数:MessageCount 同时是稳定 ID 索引分配器,命令/工件行也占位,
	// 不能直接当展示计数(system/developer 行恒被排除出 transcript)。
	displayCount := 0
	forEachAgentSessionJSONLLine(path, maxLineBytes, func(line []byte) bool {
		var row struct {
			Timestamp string `json:"timestamp"`
			Type      string `json:"type"`
			Payload   struct {
				ID            string `json:"id"`
				CWD           string `json:"cwd"`
				Model         string `json:"model"`
				ModelProvider string `json:"model_provider"`
				Git           struct {
					Branch string `json:"branch"`
				} `json:"git"`
			} `json:"payload"`
		}
		if err := json.Unmarshal(line, &row); err != nil {
			return true
		}
		if row.Type == "session_meta" {
			provider := firstNonEmpty(row.Payload.ModelProvider, "codex")
			session.ID = firstNonEmpty(session.ID, row.Payload.ID)
			session.Provider = strings.ToLower(provider)
			session.ProjectPath = firstNonEmpty(session.ProjectPath, cleanAgentProjectPath(row.Payload.CWD))
			session.Branch = firstNonEmpty(session.Branch, row.Payload.Git.Branch)
			session.Model = firstNonEmpty(session.Model, row.Payload.Model)
			session.CreatedAt = firstNonEmpty(session.CreatedAt, normalizeAgentTime(row.Timestamp))
			// 早过滤：扫描目录限制开启时，cwd 不在任一目录内则丢弃整个会话，不读 transcript
			if len(options.ScanDirs) > 0 && session.ProjectPath != "" && !pathUnderAnyScanDir(session.ProjectPath, options.ScanDirs) {
				discard = true
				return false
			}
			return true
		}
		if msg := parseCodexTranscriptMessage(line, session.MessageCount); msg.Content != "" {
			session.MessageCount++
			if session.Title == "" && msg.Role == "user" && !isJunkAgentTitle(msg.Content) {
				session.Title = truncateAgentText(msg.Content, 200)
			}
			// 与 claude reader 一致：system/developer 工件只占索引位（稳定后续消息
			// ID），不进入 transcript。本地展示路径 summarizeVibeTranscriptForDisplay
			// 早就丢弃 system 行，远端 detail 报告对齐同一语义。
			if msg.Role != "system" {
				window.add(msg)
				displayCount++
			}
		}
		return true
	})
	if discard {
		return models.AgentVibeSession{}
	}
	if session.ID == "" {
		return models.AgentVibeSession{}
	}
	session.DisplayMessageCount = &displayCount
	session.Transcript, session.TranscriptPage = window.page(session.MessageCount, options.IncludePageMeta)
	if !isSafeAgentProjectPath(session.ProjectPath) {
		session.ProjectPath = ""
	}
	if session.UpdatedAt == "" {
		session.UpdatedAt = fileUpdatedAt(path)
	}
	if session.CreatedAt == "" && len(session.Transcript) > 0 {
		session.CreatedAt = session.Transcript[0].Timestamp
	}
	return session
}

func parseCodexTranscriptMessage(line []byte, index int) models.AgentVibeMessage {
	var row struct {
		Timestamp string          `json:"timestamp"`
		Type      string          `json:"type"`
		Payload   json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(line, &row); err != nil {
		return models.AgentVibeMessage{}
	}
	role := ""
	content := ""
	switch row.Type {
	case "user", "assistant", "system":
		role = row.Type
		content = codexPayloadText(row.Payload)
	case "message":
		var payload struct {
			Role    string      `json:"role"`
			Content interface{} `json:"content"`
			Message struct {
				Role    string      `json:"role"`
				Content interface{} `json:"content"`
			} `json:"message"`
		}
		if err := json.Unmarshal(row.Payload, &payload); err != nil {
			return models.AgentVibeMessage{}
		}
		role = codexTranscriptRole(payload.Role, payload.Message.Role, payload.Content, payload.Message.Content)
		if payload.Content != nil {
			content = agentContentText(payload.Content)
		}
		if content == "" {
			content = agentContentText(payload.Message.Content)
		}
	case "response_item":
		var payload struct {
			Type    string      `json:"type"`
			Role    string      `json:"role"`
			Content interface{} `json:"content"`
			Item    struct {
				Type    string      `json:"type"`
				Role    string      `json:"role"`
				Content interface{} `json:"content"`
			} `json:"item"`
		}
		if err := json.Unmarshal(row.Payload, &payload); err != nil {
			return models.AgentVibeMessage{}
		}
		role = codexTranscriptRole(payload.Role, payload.Item.Role, payload.Content, payload.Item.Content)
		content = agentContentText(payload.Content)
		if content == "" {
			content = agentContentText(payload.Item.Content)
		}
		if role == "" && (payload.Type == "message" || payload.Item.Type == "message") {
			role = "assistant"
		}
	case "event_msg":
		var payload struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(row.Payload, &payload); err != nil {
			return models.AgentVibeMessage{}
		}
		switch payload.Type {
		case "user_message":
			role = "user"
			content = payload.Message
		case "agent_message":
			role = "assistant"
			content = payload.Message
		default:
			return models.AgentVibeMessage{}
		}
	default:
		return models.AgentVibeMessage{}
	}
	role = normalizeAgentVibeRole(role)
	content = truncateAgentText(content, agentVibeTranscriptMaxContentRunes)
	if role == "" || content == "" {
		return models.AgentVibeMessage{}
	}
	return models.AgentVibeMessage{
		ID:        stableAgentID("msg", fmt.Sprintf("%s:%d:%s", row.Timestamp, index, content)),
		Role:      role,
		Content:   content,
		Timestamp: normalizeAgentTime(row.Timestamp),
		Index:     index,
	}
}

func codexPayloadText(raw json.RawMessage) string {
	var payload struct {
		Text    string      `json:"text"`
		Content interface{} `json:"content"`
		Message struct {
			Content interface{} `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return ""
	}
	return firstNonEmpty(payload.Text, agentContentText(payload.Content), agentContentText(payload.Message.Content))
}

func codexTranscriptRole(primaryRole string, nestedRole string, primaryContent interface{}, nestedContent interface{}) string {
	explicitRole := normalizeAgentVibeRole(firstNonEmpty(primaryRole, nestedRole))
	if explicitRole == "system" {
		return explicitRole
	}
	if contentRole := firstNonEmpty(inferAgentVibeRoleFromContent(primaryContent), inferAgentVibeRoleFromContent(nestedContent)); contentRole != "" {
		return contentRole
	}
	return explicitRole
}

func inferAgentVibeRoleFromContent(value interface{}) string {
	switch typed := value.(type) {
	case []interface{}:
		seen := make(map[string]bool)
		for _, item := range typed {
			if role := inferAgentVibeRoleFromContent(item); role != "" {
				seen[role] = true
			}
		}
		switch {
		case seen["assistant"]:
			return "assistant"
		case seen["user"]:
			return "user"
		case seen["system"]:
			return "system"
		default:
			return ""
		}
	case map[string]interface{}:
		switch strings.ToLower(strings.TrimSpace(fmt.Sprint(typed["type"]))) {
		case "output_text", "output", "assistant_message":
			return "assistant"
		case "input_text", "input", "user_message":
			return "user"
		case "system_text", "developer_text", "tool_result", "tool_use", "server_tool_use":
			return "system"
		}
		if nested, ok := typed["content"]; ok {
			return inferAgentVibeRoleFromContent(nested)
		}
	}
	return ""
}

func collectClaudeVibeSessions(scanDirs []string) []models.AgentVibeSession {
	sessions, _ := collectClaudeVibeSessionsWithStats(scanDirs)
	return sessions
}

// collectClaudeVibeSessionsWithStats additionally reports how many transcript
// files the recency cap dropped, so list truncation is observable instead of
// silent.
func collectClaudeVibeSessionsWithStats(scanDirs []string) ([]models.AgentVibeSession, int) {
	home := agentHome()
	if home == "" {
		return nil, 0
	}
	root := filepath.Join(home, ".claude", "projects")
	indexFiles := listAllProjectIndexFiles(root)
	var sessions []models.AgentVibeSession
	seen := make(map[string]bool)
	// native sessionId → jsonl mtime, captured during the transcript walk.
	// Drives both the freshness-derived status overlay (records without a
	// busy/idle status) and the updated_at freshness patch below.
	transcriptFreshness := make(map[string]time.Time)
	// Provenance: entries whose freshness fell back to the file mtime (the
	// jsonl carried no parseable message timestamps). mtime means "the file was
	// touched", not "the conversation was active" — those entries are excluded
	// from the updated_at freshness patch below so a mere touch cannot float a
	// dead session (2026-10-15 incident family).
	transcriptFreshnessFromMtime := make(map[string]bool)
	for _, indexPath := range indexFiles {
		raw, err := os.ReadFile(indexPath)
		if err != nil {
			continue
		}
		var index struct {
			OriginalPath string `json:"originalPath"`
			Entries      []struct {
				SessionID    string `json:"sessionId"`
				FirstPrompt  string `json:"firstPrompt"`
				Summary      string `json:"summary"`
				CustomTitle  string `json:"customTitle"`
				MessageCount int    `json:"messageCount"`
				Created      string `json:"created"`
				Modified     string `json:"modified"`
				GitBranch    string `json:"gitBranch"`
				ProjectPath  string `json:"projectPath"`
				IsSidechain  bool   `json:"isSidechain"`
			} `json:"entries"`
		}
		if err := json.Unmarshal(raw, &index); err != nil {
			continue
		}
		for _, entry := range index.Entries {
			if entry.SessionID == "" || entry.IsSidechain {
				continue
			}
			// 探针会话在 index 通道同样排除：firstPrompt 恰为探针哨兵且条目极小
			// 的视为 CLI 能力探测残留（2026-09-23 vibe-on-phone-75 事故），不入
			// 会话快照；真实会话条目不受影响。
			if strings.TrimSpace(entry.FirstPrompt) == claudeEffortProbePrompt && entry.MessageCount <= 2 {
				continue
			}
			projectPath := firstNonEmpty(entry.ProjectPath, index.OriginalPath)
			if !isSafeAgentProjectPath(projectPath) {
				continue
			}
			// 早过滤：扫描目录限制开启时，projectPath 不在目录内则跳过（连 session 文件都不读）
			if len(scanDirs) > 0 && !pathUnderAnyScanDir(cleanAgentProjectPath(projectPath), scanDirs) {
				continue
			}
			titleSource := firstNonEmpty(entry.CustomTitle, entry.Summary)
			if isJunkAgentTitle(titleSource) {
				titleSource = ""
			}
			if strings.TrimSpace(titleSource) == "" && !isJunkAgentTitle(entry.FirstPrompt) {
				titleSource = entry.FirstPrompt
			}
			// 幽灵校验:CC 懒更新索引且 30 天清理会删光旧转录,残留条目的
			// jsonl 可能早已不存在——上报这种幽灵会在手机端变成详情永远
			// not found 的死卡片(2026-10-18 审计:本机 226/226 条目无 jsonl,
			// 每次 hello 携带 ~35 个死会话)。转录文件与索引同目录,Stat 一次
			// 即可拦截。
			if _, err := os.Stat(filepath.Join(filepath.Dir(indexPath), entry.SessionID+".jsonl")); err != nil {
				continue
			}
			session := models.AgentVibeSession{
				ID:           "claude_" + entry.SessionID,
				Provider:     "claude",
				Tool:         "claude",
				ProjectPath:  cleanAgentProjectPath(projectPath),
				Title:        truncateAgentText(titleSource, 200),
				Summary:      truncateAgentText(firstNonEmpty(entry.Summary, entry.CustomTitle), 500),
				Mode:         "vibe",
				Status:       "closed",
				MessageCount: entry.MessageCount,
				Branch:       entry.GitBranch,
				CreatedAt:    normalizeAgentTime(entry.Created),
				UpdatedAt:    normalizeAgentTime(entry.Modified),
			}
			sessions = append(sessions, session)
			seen[session.ID] = true
		}
	}
	transcriptFiles, transcriptDropped, walkTruncated := findRecentAgentFilesWithStats(root, "*.jsonl", agentVibeSessionFileScanLimit)
	if transcriptDropped > 0 || walkTruncated {
		logger.Debug(fmt.Sprintf("[AGENT-INVENTORY] claude_jsonl_scan_truncated dropped=%d walk_truncated=%t", transcriptDropped, walkTruncated))
	}
	for _, path := range transcriptFiles {
		if strings.Contains(path, string(filepath.Separator)+"subagents"+string(filepath.Separator)) {
			continue
		}
		session, updatedAtFromMtime := readAgentVibeClaudeSummary(path, scanDirs)
		if session.ID == "" {
			continue
		}
		// 残壳过滤:全程无可渲染消息的 jsonl(仅 harness 工件行,如 /clear
		// 残留)Transcript 热窗为空——上报它们只会在手机上制造"计数非零但
		// 点开无内容"的空会话(2026-10-18 审计实测 15 个 husk)。热窗虽只
		// 保留尾部,但这类文件总共只有几行工件,空窗即全文件空。
		if len(session.Transcript) == 0 {
			// 即便是残壳,也要把 reader 的"已知 0"回灌给索引通道已入列的同一
			// 会话——索引只知道 MessageCount(含命令行),否则服务端仍会把残壳
			// 当成有历史的会话(2026-10-18 事故)。
			propagateDisplayMessageCount(sessions, session)
			continue
		}
		// Capture freshness for EVERY walked session — including ones already
		// claimed by the index pass (a resumed conversation): the patch below
		// needs their activity time to replace the stale index `modified`.
		// Freshness is the reader-derived LAST REAL MESSAGE time, not the file
		// mtime: a TUI left open keeps appending metadata-only records (draft
		// prompts, cost-state, mode switches) for hours after the conversation
		// ended, and mtime freshness used to float those dead sessions to the
		// top of the phone's list and read as an in-flight turn.
		fresh := parseAgentRFC3339(session.UpdatedAt)
		if updatedAtFromMtime {
			// reader 兜底:UpdatedAt 本身就是 mtime——标记 provenance,
			// 不配参与下方 freshness patch(文件被摸 ≠ 对话活跃)。
			transcriptFreshnessFromMtime[strings.TrimPrefix(session.ID, "claude_")] = true
		}
		if fresh.IsZero() {
			if info, err := os.Stat(path); err == nil {
				fresh = info.ModTime()
				transcriptFreshnessFromMtime[strings.TrimPrefix(session.ID, "claude_")] = true
			}
		}
		if !fresh.IsZero() {
			transcriptFreshness[strings.TrimPrefix(session.ID, "claude_")] = fresh
		}
		if seen[session.ID] {
			// 索引通道已入列:reader 的显示计数比索引的 MessageCount 更准,
			// 先回灌再跳过,避免同一会话被重复上报。
			propagateDisplayMessageCount(sessions, session)
			continue
		}
		sessions = append(sessions, session)
		seen[session.ID] = true
	}
	// updated_at freshness patch: Claude Code writes sessions-index.json
	// lazily, so a RESUMED conversation keeps its index `modified` from the
	// previous turn while its jsonl is appended live. PhoneServer feeds
	// lastActiveAt from updated_at — leaving it stale lets the server's
	// stale-run sweeper (10 min quiet) flap a mid-turn session to "timed out"
	// and back on every inventory push. Walk-sourced sessions already carry
	// the same mtime here, so the max() is a no-op for them.
	for index := range sessions {
		nativeID := strings.TrimPrefix(sessions[index].ID, "claude_")
		mt, ok := transcriptFreshness[nativeID]
		if !ok {
			continue
		}
		// mtime 兜底的 freshness 不参与推进:它只证明"文件被摸过",不证明
		// "对话活跃"——任何触碰(jsonl 被 CLI 重写、同步工具、索引刷新)都会
		// 把死了几个月的会话顶新,正是 2026-10-15 事故的机制家族。只有
		// reader 推导的最后真消息时间才配当活跃钟。
		if transcriptFreshnessFromMtime[nativeID] {
			continue
		}
		if mtRFC := mt.UTC().Format(time.RFC3339); compareRFC3339(sessions[index].UpdatedAt, mtRFC) < 0 {
			sessions[index].UpdatedAt = mtRFC
		}
	}
	// Claude Code persists the conversation title the user set via /rename in
	// two volatile places: sessions-index.json entries ("customTitle" — only
	// written for indexed projects and skippable on unclean exits) and
	// ~/.claude/sessions/<pid>.json ("name" — pruned with old processes, not
	// always promptly). The index pass already prefers customTitle over
	// summary/firstPrompt; this overlay then competes live pid records against
	// the agent's durable rename cache (last-writer-wins on the agent clock) so
	// a rename, once observed, never reverts — even after Claude Code prunes
	// the pid file.
	renameRecords := loadClaudeRenameRecords(home)
	applyClaudeRenameNames(sessions, renameRecords, transcriptFreshness, home)
	// After the overlay has settled the cache, repair the desktop-side mirror
	// (transcript custom-title line + sidecar) for phone renames that a live
	// Claude Code process has since buried under newer writes.
	convergePhoneRenameMirrors(home, renameRecords)
	return sessions, transcriptDropped
}

// listAllProjectIndexFiles enumerates every project directory under the
// Claude projects root and returns its sessions-index.json. Index files are
// tiny and few, so reading all of them is deterministic and loss-free —
// unlike the recency-capped transcript walk, no project's renamed
// conversation can silently fall off the list because its directory is old.
func listAllProjectIndexFiles(root string) []string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(root, entry.Name(), "sessions-index.json")
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			out = append(out, path)
		}
	}
	return out
}

// agentRenamePidRecord is a /rename title from one per-process Claude session
// record (~/.claude/sessions/<pid>.json). PID and UpdatedAt drive the
// liveness check and the last-writer-wins competition against the durable
// rename cache.
type agentRenamePidRecord struct {
	Name string
	// NameSource is Claude Code's provenance for Name:
	// user|peer|hook|derived|collision|auto (empty on older builds).
	// Only deliberate sources may outrank an existing explicit title —
	// CC rewrites the auto/derived record's updatedAt on every status
	// write while keeping the old name, which used to silently revert
	// phone renames (see agentRenameSourceExplicit). Generated names also
	// never stamp title_updated_at: that stamp is PhoneServer's
	// "already explicitly named" guard for Auto Session Title.
	NameSource string
	// NameSince is when the current Name was set (UNIX ms in real records).
	// It is STABLE, unlike UpdatedAt which churns on every busy/idle rewrite;
	// rename ordering/stamps must use NameSince when present.
	NameSince time.Time
	PID       int
	Status    string
	UpdatedAt time.Time
	// StatusUpdatedAt is when the current Status was written (UNIX ms in real
	// 2.1.x records; falls back to UpdatedAt, then to the file mtime). It is
	// the lower bound of "this busy state began" and anchors the
	// transcript-turn-end reconcile for stale busy records: a CC-written
	// turn_end marker timestamped AFTER StatusUpdatedAt proves the turn the
	// busy state belonged to has since finished.
	StatusUpdatedAt time.Time
	// MessagingSocketPath is the cross-session messaging UDS socket written by
	// CC >= 2.1.224 (~/.claude/sessions/<pid>.json). Empty on older versions,
	// which is exactly the capability gate for the TUI sync injector.
	MessagingSocketPath string
}

// loadClaudeRenameRecords reads ~/.claude/sessions/*.json and returns a map
// from native Claude Code sessionId to the record of the process that last
// touched it. Files are named by PID and pruned for old processes (not always
// promptly), so a record may outlive its process — isPidAlive decides whether
// it may still compete for the title.
//
// Records WITHOUT a user-set name are kept on purpose: the live busy/idle
// status overlay and the digest read them too. The previous `name == ""`
// guard silently dropped them, which disabled the running signal for every
// session the user never /rename'd (the overwhelmingly common case — the
// same fixture-vs-production blindness as the ms-timestamp bug). The rename
// competition itself still ignores empty names (applyClaudeRenameNames).
func loadClaudeRenameRecords(home string) map[string]agentRenamePidRecord {
	out := map[string]agentRenamePidRecord{}
	if home = strings.TrimSpace(home); home == "" {
		return out
	}
	files, err := filepath.Glob(filepath.Join(home, ".claude", "sessions", "*.json"))
	if err != nil || len(files) == 0 {
		return out
	}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		var row struct {
			SessionID           string      `json:"sessionId"`
			Name                string      `json:"name"`
			NameSource          string      `json:"nameSource"`
			NameSince           interface{} `json:"nameSince"`
			PID                 int         `json:"pid"`
			Status              string      `json:"status"`
			UpdatedAt           interface{} `json:"updatedAt"`
			StatusUpdatedAt     interface{} `json:"statusUpdatedAt"`
			MessagingSocketPath string      `json:"messagingSocketPath"`
		}
		if err := json.Unmarshal(raw, &row); err != nil {
			continue
		}
		if row.SessionID == "" {
			continue
		}
		// statusUpdatedAt is the field CC stamps on every status write
		// (verified in real 2.1.286 records, alongside updatedAt); older
		// builds omit it — fall back to updatedAt, then to the file mtime
		// (pidRecordTimestamp's own chain).
		statusAt := pidRecordTimeValue(row.StatusUpdatedAt)
		if statusAt.IsZero() {
			statusAt = pidRecordTimestamp(row.UpdatedAt, file)
		}
		out[row.SessionID] = agentRenamePidRecord{
			Name:                strings.TrimSpace(row.Name),
			NameSource:          strings.TrimSpace(row.NameSource),
			NameSince:           pidRecordTimeValue(row.NameSince),
			PID:                 row.PID,
			Status:              strings.TrimSpace(row.Status),
			UpdatedAt:           pidRecordTimestamp(row.UpdatedAt, file),
			StatusUpdatedAt:     statusAt,
			MessagingSocketPath: strings.TrimSpace(row.MessagingSocketPath),
		}
	}
	return out
}

// pidRecordTimestamp decodes the pid record's updatedAt. Claude Code writes it
// as UNIX MILLISECONDS (a JSON number — verified in real
// ~/.claude/sessions/<pid>.json files); seconds or RFC3339 strings are
// tolerated for other CC versions. Decoding must never fail the record, so
// anything unrecognizable falls back to the file's mtime (the freshest
// observable write time).
func pidRecordTimestamp(value interface{}, file string) time.Time {
	if ts := pidRecordTimeValue(value); !ts.IsZero() {
		return ts
	}
	if info, err := os.Stat(file); err == nil {
		return info.ModTime()
	}
	return time.Time{}
}

// pidRecordTimeValue decodes an optional pid-record timestamp (UNIX ms, UNIX
// seconds or RFC3339). Unlike pidRecordTimestamp it never falls back to the
// file mtime: callers use it for fields whose ABSENCE is meaningful (e.g.
// nameSince before any user rename) and must get the zero time back.
func pidRecordTimeValue(value interface{}) time.Time {
	switch v := value.(type) {
	case float64:
		ms := int64(v)
		if ms > 0 {
			if ms < 1_000_000_000_000 { // small enough to be seconds, not millis
				return time.Unix(ms, 0)
			}
			return time.UnixMilli(ms)
		}
	case string:
		if ts := renameTimestamp(v); !ts.IsZero() {
			return ts
		}
	}
	return time.Time{}
}

// wireAgentRenameSource maps a winning cache entry's provenance onto the
// PhoneServer wire value. Phone renames and legacy entries are user intent;
// Claude Code's generated labels (derived/auto/collision) are forwarded
// verbatim so the server can keep them from claiming title ownership.
func wireAgentRenameSource(entry agentRenameCacheEntry) string {
	if entry.Origin == agentRenameOriginPhone {
		return "user"
	}
	if s := strings.ToLower(strings.TrimSpace(entry.Source)); s != "" {
		return s
	}
	// 空 source 的历史条目：名字若是 CC 的派生占位名，必须如实上报 derived。
	// 回落成 "user" 会让 PhoneServer 当成用户改名并盖上 title_updated_at，
	// 从而永久短路 Auto Session Title。
	if agentRenameLooksLikeDerivedSlug(entry.Name, entry.ProjectPath) {
		return "derived"
	}
	return "user"
}

// claudeStatusFreshnessWindow bounds the freshness-derived "running" signal for
// sessions whose pid record carries no usable status (older Claude Code builds
// never write one; headless/sdk entrypoints never do either — verified on real
// 2.1.x records). A recent REAL message (user/assistant) means work is in
// flight; the signal decays on its own once messages stop, so an
// open-but-quiet session falls back to idle. Metadata-only writes (draft
// prompts, cost-state) do not count — mtime freshness used to read them as an
// in-flight turn. This decay is what keeps the branch from resurrecting the
// pre-437bc99 "live process == forever running" bug.
const claudeStatusFreshnessWindow = 3 * time.Minute

// codexStatusFreshnessWindow bounds the freshness-derived "running" signal for
// codex sessions. Codex keeps no per-pid status records (~/.codex has no
// equivalent of ~/.claude/sessions/<pid>.json — verified on real 0.172.x), so
// unlike the claude branch there is no isPidAlive gate; the only usable
// liveness clock is the rollout source file's mtime. The window decays on its
// own once the file stops growing, so a process that exited right after its
// last write reads as "running" for at most one window — the same self-capping
// semantics the claude branch leans on (pre-437bc99 lesson). Known limitation
// (documented, accepted): if the codex TUI appends non-content lines while
// idle, mtime freshness reads warm-idle as running; the upgrade path is
// deriving lastMessageAt in the codex reader (claude precedent :1906).
const codexStatusFreshnessWindow = 3 * time.Minute

// claudeBackgroundFreshnessWindow bounds how fresh a subagent lane transcript
// write must be to display "background" (2026-11-28 批,对抗检查 rank5 的产品
// 拍板形态). Same value as the main freshness window; separate constant so the
// two can be tuned apart — widening this one past the decay discipline would
// revive the zombie-family bugs the 11-18 reconcile was built to kill.
const claudeBackgroundFreshnessWindow = 3 * time.Minute

// claudeSubagentLaneActive reports whether any subagent lane transcript under
// <projects>/<dir>/<sid>/subagents/ was written within
// claudeBackgroundFreshnessWindow. Claude lays lanes out as a directory named
// after the session, sibling of the session jsonl (live-verified layout). The
// walk skips these directories entirely (45c63fab anti-crowding: subagent
// jsonl once crowded 1263/1333 real transcripts out of the discovery window),
// so lane activity is invisible to the main freshness signal — this helper
// re-feeds it. ReadDir + stat only: file contents are never read.
func claudeSubagentLaneActive(home, nativeSessionID string) bool {
	transcript := ccPeerSessionJSONL(home, nativeSessionID)
	if transcript == "" {
		return false
	}
	laneDir := filepath.Join(filepath.Dir(transcript), nativeSessionID, "subagents")
	entries, err := os.ReadDir(laneDir)
	if err != nil {
		return false
	}
	freshFloor := time.Now().Add(-claudeBackgroundFreshnessWindow)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if info, err := entry.Info(); err == nil && info.ModTime().After(freshFloor) {
			return true
		}
	}
	return false
}

// claudeLaneStatus maps an ENDED main turn to background/idle by lane
// freshness: a live subagent lane shows the fine-grained "background" instead
// of a misleading idle, and decays back to idle once the lane goes quiet. It
// must never return "running" — the main-turn signals own that state.
func claudeLaneStatus(home, nativeID string) string {
	if claudeSubagentLaneActive(home, nativeID) {
		return "background"
	}
	return "idle"
}

// claudeBusyReconcileTailBytes bounds the transcript tail read for the stale
// busy reconcile: turn-end markers (system/turn_duration, written at turn end)
// live at the file tail, so the last 64KB is always enough — never read whole
// transcripts (they grow to tens of MB).
const claudeBusyReconcileTailBytes = 64 * 1024

// claudeBusyTurnEndedAfterRecord reports whether the session transcript's tail
// carries a CC-written turn-end marker whose timestamp is NEWER than the pid
// record's busy write time. That is content proof the turn the busy state
// belonged to has since finished — i.e. CC missed the busy→idle rewrite
// (verified against CC CLI 2.1.286: the turn_duration line lands in the
// transcript while the pid record stays busy), and the inventory must show
// idle instead of a zombie "running".
//
// Evidence rules (2026-11-18 定案铁律):
//   - NEVER judge by file mtime staleness — a legitimately running turn can
//     legally go quiet for over an hour. Only the turn-end marker's own
//     timestamp counts.
//   - The LAST tail marker decides: a marker at/earlier than the busy write
//     means a newer turn has since started on this same file → still busy.
//     (Finding an older marker first and stopping would flip a live turn.)
//   - No marker / no transcript / no busy time / unparsable evidence → false:
//     keep today's semantics (display busy; records without a usable status
//     fall back to the freshness window as before).
//
// turn_duration and stop_hook_summary are CC's per-turn-end marker pair
// (1:1 with real turns, <5ms apart — verified on real 2.1.286 transcripts),
// so both count as the same turn-end evidence. Sidechain rows are skipped.
func claudeBusyTurnEndedAfterRecord(home, nativeSessionID string, busyAt time.Time) bool {
	if busyAt.IsZero() {
		return false
	}
	path := ccPeerSessionJSONL(home, nativeSessionID)
	if path == "" {
		return false
	}
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return false
	}
	offset := info.Size() - claudeBusyReconcileTailBytes
	if offset < 0 {
		offset = 0
	}
	buf := make([]byte, info.Size()-offset)
	if _, err := file.ReadAt(buf, offset); err != nil && err != io.EOF {
		return false
	}
	ended := false
	for _, line := range bytes.Split(buf, []byte("\n")) {
		ts := claudeTurnEndTimestamp(line)
		if ts.IsZero() {
			continue
		}
		// Keep scanning: the LAST marker wins. A marker after the busy write
		// proves the frozen turn ended; a later marker at/before it proves a
		// newer turn started (record refreshed after its turn_end) — back to
		// busy.
		ended = ts.After(busyAt)
	}
	return ended
}

// claudeTurnEndTimestamp parses one transcript line's turn-end marker
// timestamp (RFC3339). Returns the zero time for anything that is not a
// CC-written system/turn_duration or system/stop_hook_summary row (including
// a tail-boundary partial line — truncated JSON cannot unmarshal).
func claudeTurnEndTimestamp(line []byte) time.Time {
	var row struct {
		Type        string `json:"type"`
		Subtype     string `json:"subtype"`
		IsSidechain bool   `json:"isSidechain"`
		Timestamp   string `json:"timestamp"`
	}
	if json.Unmarshal(line, &row) != nil {
		return time.Time{}
	}
	if row.Type != "system" || row.IsSidechain {
		return time.Time{}
	}
	switch strings.TrimSpace(row.Subtype) {
	case "turn_duration", "stop_hook_summary":
		return renameTimestamp(row.Timestamp)
	}
	return time.Time{}
}

// applyClaudeRenameNames overlays user-set /rename titles and the live-status
// signal onto the collected Claude sessions, keyed by native sessionId (the
// "claude_"-stripped session ID). A live pid record competes with the durable
// rename cache by updatedAt; a dead pid record may only seed the cache when no
// entry exists yet, so zombie pid files can never shadow a newer rename
// (previously every pid file overwrote unconditionally in glob order). Newly
// observed pid names are merged into the cache so titles survive Claude Code's
// pid-file pruning. transcriptFreshness (native sessionId → jsonl mtime)
// backs the status branch for records without a busy/idle status. home is the
// scanned agent home, used to resolve the native transcript for the stale-busy
// content reconcile.
func applyClaudeRenameNames(sessions []models.AgentVibeSession, records map[string]agentRenamePidRecord, transcriptFreshness map[string]time.Time, home string) {
	renameCache := loadAgentRenameCache()
	observed := map[string]agentRenameCacheEntry{}
	purged := map[string]bool{}
	for index := range sessions {
		if !strings.HasPrefix(sessions[index].ID, "claude_") {
			continue
		}
		nativeID := strings.TrimPrefix(sessions[index].ID, "claude_")
		record, hasRecord := records[nativeID]
		cached, hasCached := renameCache[nativeID]

		winner := agentRenameCacheEntry{}
		winnerTS := time.Time{}
		if hasCached {
			winner = cached
			winnerTS = renameTimestamp(cached.UpdatedAt)
		}
		alive := hasRecord && isPidAlive(record.PID)
		if alive {
			// Follow Claude Code's own busy/idle signal when the record has
			// one: "running" means a task is executing, not merely that a TUI
			// window is open (an idle TUI at the prompt used to show as
			// forever "in progress" on the phone).
			//
			// Records with no usable status (missing/null/empty/unknown — Go
			// unmarshal collapses all of them to "") fall back to transcript
			// freshness: an appended-within-the-window jsonl means a turn is
			// in flight, and the signal decays so it can never stick as a
			// permanent "running" on an idle session.
			switch {
			case record.Status == "busy":
				// Content reconcile for stale busy records (2026-11-18 定案):
				// CC 2.1.286 misses the busy→idle rewrite when a turn ends
				// (only the transcript turn_duration line lands), so the pid
				// record freezes on busy and the list mirrors a zombie
				// "running" forever. A CC-written turn-end marker timestamped
				// AFTER the busy write is content proof the turn finished.
				// Display-only: CC's files are never rewritten and no synthetic
				// frames are emitted.
				//
				// An ended turn is NOT the end of the story (2026-11-28 批):
				// in-process subagent lanes keep working after the main turn
				// closes (live-verified: main transcript quiet at turn_duration
				// while subagents/*.jsonl still appending). Show the
				// fine-grained "background" instead of a misleading idle; the
				// lane signal decays back to idle on its own.
				if claudeBusyTurnEndedAfterRecord(home, nativeID, record.StatusUpdatedAt) {
					sessions[index].Status = claudeLaneStatus(home, nativeID)
				} else {
					sessions[index].Status = "running"
				}
			case record.Status == "idle":
				// CC-written idle also only proves the MAIN turn ended — the
				// same lane rule applies.
				sessions[index].Status = claudeLaneStatus(home, nativeID)
			case time.Since(transcriptFreshness[nativeID]) < claudeStatusFreshnessWindow:
				sessions[index].Status = "running"
			default:
				sessions[index].Status = "idle"
			}
		}

		recordHasName := hasRecord && record.Name != ""
		recordExplicit := recordHasName && agentRenameSourceExplicit(record.NameSource)
		// Claude Code bumps updatedAt on every status write while the name
		// stays put, so ordering/stamps must use the stable nameSince when the
		// record carries one (older builds omit it).
		recordStamp := record.NameSince
		if recordStamp.IsZero() {
			recordStamp = record.UpdatedAt
		}

		// Legacy reconciliation: before provenance existed the overlay cached
		// CC-generated names as if they were user renames (origin=local, no
		// Source). When a live record proves the same name was generated, drop
		// the poisoned entry so it stops stamping and blocking auto-title.
		// Entries with an explicit Source (including the parallel fix's new
		// entries) are never purged here.
		if recordHasName && !recordExplicit && hasCached &&
			cached.Name == record.Name && cached.Origin == agentRenameOriginLocal &&
			strings.TrimSpace(cached.Source) == "" {
			delete(renameCache, nativeID)
			purged[nativeID] = true
			hasCached = false
			cached = agentRenameCacheEntry{}
			winner = agentRenameCacheEntry{}
			winnerTS = time.Time{}
		}

		if recordHasName {
			recordEntry := agentRenameCacheEntry{
				Name:        record.Name,
				Origin:      agentRenameOriginLocal,
				Source:      record.NameSource,
				UpdatedAt:   renameStamp(recordStamp),
				ProjectPath: sessions[index].ProjectPath,
			}
			cachedExplicit := hasCached && agentRenameEntryExplicit(cached)
			switch {
			case hasCached && cached.Name == record.Name:
				// Same-name timestamp churn: Claude Code keeps rewriting a live
				// pid record's updatedAt/status while the session is active.
				// Nothing user-visible changed — keep the cache winner as-is so
				// the cache file, title_updated_at and the digest all stay put.
			case !hasCached:
				// First sight: a pid record seeds the cache even when its
				// process is already dead, making the name durable.
				winner, winnerTS = recordEntry, recordStamp
			case recordExplicit && !cachedExplicit:
				// A deliberate local rename outranks an automatic label no
				// matter how fresh the label's updatedAt is.
				winner, winnerTS = recordEntry, recordStamp
			case alive && recordStamp.After(winnerTS) && (recordExplicit || !cachedExplicit):
				// A live record with a different, strictly newer name competes
				// last-writer-wins WITHIN a class. A non-explicit (auto/
				// derived/collision) label never overtakes a deliberate cached
				// title: Claude Code bumps those labels' updatedAt on ordinary
				// status writes, which used to silently revert phone renames.
				// Dead pid records can never retake (zombie rule).
				winner, winnerTS = recordEntry, recordStamp
			}
		}
		if winner.Name == "" {
			continue
		}
		if agentRenameEntryExplicit(winner) {
			sessions[index].Title = truncateAgentText(winner.Name, 200)
			if sessions[index].Summary == "" {
				sessions[index].Summary = truncateAgentText(winner.Name, 500)
			}
			sessions[index].TitleUpdatedAt = winner.UpdatedAt
			sessions[index].TitleSource = wireAgentRenameSource(winner)
			if winner.Origin == agentRenameOriginLocal {
				observed[nativeID] = winner
			}
			continue
		}
		// A generated label is a display fallback only: never Summary
		// (PhoneServer maps it onto objective) and never title_updated_at
		// (that stamp is Auto Session Title's "already explicitly named"
		// guard). It is still cached so the label survives pid-file pruning.
		// A bare "derived" label is a project slug and must not replace a
		// better indexed title; CC's own LLM titles ("auto") and collision
		// variants may.
		source := strings.ToLower(strings.TrimSpace(winner.Source))
		if strings.TrimSpace(sessions[index].Title) == "" || source == "auto" || source == "collision" {
			sessions[index].Title = truncateAgentText(winner.Name, 200)
			sessions[index].TitleSource = wireAgentRenameSource(winner)
		} else if agentRenameLooksLikeDerivedSlug(winner.Name, winner.ProjectPath) {
			// 索引里有更好的标题，本条缓存只是 CC 的派生占位名：标题不覆盖，
			// 但来源仍要标注。留空会被服务端当成用户改名并盖上 title_updated_at。
			sessions[index].TitleSource = wireAgentRenameSource(winner)
		}
		if winner.Origin == agentRenameOriginLocal {
			observed[nativeID] = winner
		}
	}
	// Apply BOTH mutations in one fresh read-modify-write. Saving the snapshot
	// loaded at the top of this pass would clobber a rename observed in this
	// scan (or a phone rename written concurrently between load and save) with
	// stale data — the cache is durable precisely so an observed rename
	// survives pid-file pruning, so losing that write is permanent. The cycle
	// runs under agentRenameCacheMu so it cannot interleave with
	// handleRemoteAIRename's write on the WS read-loop goroutine.
	if len(observed) > 0 || len(purged) > 0 {
		persistErr := updateAgentRenameCache(func(entries map[string]agentRenameCacheEntry) bool {
			changed := false
			for sid := range purged {
				if _, ok := entries[sid]; ok {
					delete(entries, sid)
					changed = true
				}
			}
			for sid, entry := range observed {
				before, existed := entries[sid]
				mergeAgentRenameEntry(entries, sid, entry)
				if !existed || entries[sid] != before {
					changed = true
				}
			}
			return changed
		})
		if persistErr != nil {
			logger.Warn("[AGENT-RENAME] cache_persist_failed error=" + persistErr.Error())
		}
	}
}

func renameStamp(ts time.Time) string {
	if ts.IsZero() {
		return ""
	}
	return ts.UTC().Format(time.RFC3339Nano)
}

func readClaudeSessionMeta(path string) models.AgentVibeSession {
	return readClaudeSessionMetaWithLimit(path, agentVibeTranscriptMaxMessages)
}

func readClaudeSessionMetaWithLimit(path string, maxMessages int) models.AgentVibeSession {
	session, _ := readClaudeSessionMetaWithOptions(path, agentVibeSessionReadOptions{Limit: maxMessages})
	return session
}

func readClaudeSessionMetaWithOptions(path string, options agentVibeSessionReadOptions) (models.AgentVibeSession, bool) {
	options = normalizeAgentVibeSessionReadOptions(options)
	window := newAgentVibeTranscriptWindow(options)
	var session models.AgentVibeSession
	session.Provider = "claude"
	session.Tool = "claude"
	session.Mode = "vibe"
	session.Status = "closed"
	var firstUserPrompt string
	userPromptCount := 0
	// 可渲染消息数:MessageCount 同时承担稳定 ID 索引分配,命令/工件行也占位,
	// 不是展示计数(见 Claude reader 内 "索引照旧自增" 注释)。
	displayCount := 0
	var lastMessageAt time.Time
	// 早退（sidechain / ScanDirs 丢弃）必须整体返回空结构体：过滤点之后循环
	// 后处理不能把已部分填充的 session 当有效会话放行。
	discard := false
	maxLineBytes := options.MaxLineBytes
	if maxLineBytes <= 0 {
		maxLineBytes = agentVibeJSONLMaxLineBytes
	}
	forEachAgentSessionJSONLLine(path, maxLineBytes, func(line []byte) bool {
		var row struct {
			Timestamp       string `json:"timestamp"`
			Type            string `json:"type"`
			CWD             string `json:"cwd"`
			SessionID       string `json:"sessionId"`
			GitBranch       string `json:"gitBranch"`
			IsSidechain     bool   `json:"isSidechain"`
			IsMeta          bool   `json:"isMeta"`
			SourceToolUseID string `json:"sourceToolUseID"`
			// Message 用 RawMessage：非 user/assistant 行（进度、summary、元数据）
			// 完全跳过深解析；user/assistant 行也只把 content 反序列化一次——
			// 历史上 Message interface{} 让每一行的整棵消息树都被深解析，再经
			// claudeMessageText / inferAgentVibeRoleFromClaudeMessage 各做一次
			// Marshal→Unmarshal 往返，liang-dev 实测冷扫描 32s 里 ~40% 耗在这。
			Message json.RawMessage `json:"message"`
		}
		if err := json.Unmarshal(line, &row); err != nil {
			return true
		}
		if row.IsSidechain {
			discard = true
			return false
		}
		if session.ID == "" && strings.TrimSpace(row.SessionID) != "" {
			session.ID = "claude_" + row.SessionID
		}
		if session.ProjectPath == "" {
			session.ProjectPath = cleanAgentProjectPath(row.CWD)
		}
		// 早过滤：扫描目录限制开启时，cwd 不在任一目录内则丢弃整个会话，不读 transcript
		if len(options.ScanDirs) > 0 && session.ProjectPath != "" && !pathUnderAnyScanDir(session.ProjectPath, options.ScanDirs) {
			discard = true
			return false
		}
		if session.Branch == "" {
			session.Branch = row.GitBranch
		}
		if session.CreatedAt == "" {
			session.CreatedAt = normalizeAgentTime(row.Timestamp)
		}
		var commandRecord bool
		var rawText string
		if row.Type == "user" || row.Type == "assistant" {
			msgView, _ := parseAgentClaudeMessageView(row.Message)
			rawText = claudeMessageTextFromView(msgView)
			// harness 工件 = slash 命令流水 ∪ CC 注入行。Claude Code 会把 Skill 工具
			// 装载的 skill 全文以 user 行写回 jsonl（isMeta+sourceToolUseID 标记），
			// 并把 /命令回显与系统提醒写成 <local-command-stdout>/<system-reminder>
			// 前缀行（部分 CLI 版本这两类不带 isMeta）。不丢它们手机就会把几千字
			// skill 文档渲染成用户气泡（2026-10-07 ai_import_c7e27e3a 实锤）。
			commandRecord = row.Type == "user" && (isClaudeSlashCommandRecord(rawText) ||
				row.IsMeta || row.SourceToolUseID != "" || isClaudeInjectedRecordText(rawText))
			// CLI 错误占位(2026-10-15 事故实锤):回合失败时 Claude Code 会往
			// jsonl 追加整条 "API Error: ..." 的 assistant 记录(liang-dev 本地
			// 代理死亡后 12 连 api_error,最后一条把死会话的 UpdatedAt 顶到
			// 05:15:34,inventory 上报后服务端把死了两个月的会话顶上列表顶部)。
			// 评审(2026-10-16)指出的吞真回复风险:模型真实回答也可能以
			// "API Error" 开头(本机高频运维语境,用户就在问 API 错误)。
			// 折中:errorRecord 只把该行排除出【活跃钟】,照常进 transcript
			// 气泡(CLI 本就把它写成 assistant 记录,TUI --resume 也可见)
			// ——内容不丢,时钟不被污染。索引照旧自增。
			errorRecord := row.Type == "assistant" && isClaudeAPIErrorRecord(rawText)
			if text := truncateAgentText(rawText, agentVibeTranscriptMaxContentRunes); text != "" {
				messageIndex := session.MessageCount
				session.MessageCount++
				role := firstNonEmpty(inferAgentVibeRoleFromClaudeMessageView(msgView), normalizeAgentVibeRole(row.Type))
				// tool_result/system 工件只占索引位、不再进入 transcript。直播视图里
				// 工具输出走结构化事件（ai.command 等），从不进对话流；历史解析若把它们
				// 摊平成 system 消息，手机端就会渲染出一墙 "Updated task #N status" /
				// "[1]+ Done ..." 状态行。索引照旧自增，保证后续消息的 stableAgentID
				// 与旧解析及已入库消息一致（否则 server 按 id upsert 会重复存储）。
				// slash 命令流水与 CC 注入行（skill 全文、命令回显、系统提醒）同理：
				// 是 UI 工件而非对话，走同一条跳过路径——不进气泡、不进标题、
				// 不推进活跃时间。
				if role != "system" && !commandRecord {
					if row.Type == "user" {
						userPromptCount++
						if firstUserPrompt == "" {
							firstUserPrompt = text
						}
					}
					window.add(models.AgentVibeMessage{
						ID:        stableAgentID("msg", fmt.Sprintf("%s:%d:%s", row.Timestamp, messageIndex, text)),
						Role:      role,
						Content:   text,
						Timestamp: normalizeAgentTime(row.Timestamp),
						Index:     messageIndex,
					})
					displayCount++
				}
				if !commandRecord && !errorRecord {
					// 活跃时间取最后一条真实消息的时间戳：TUI 开在提示符时 jsonl 仍会被
					// last-prompt 草稿 / cost-state / mode 切换等元数据持续写新（真机会话
					// 在最后一条消息之后被续命数小时），mtime 不能再当活动时间用。
					if ts := normalizeAgentTime(row.Timestamp); ts != "" {
						if parsed, err := time.Parse(time.RFC3339, ts); err == nil && parsed.After(lastMessageAt) {
							lastMessageAt = parsed
						}
					}
				}
			}
		}
		if session.Title == "" && row.Type == "user" && !commandRecord {
			if rawText != "" && !isJunkAgentTitle(rawText) {
				session.Title = truncateAgentText(rawText, 200)
			}
		}
		return true
	})
	if discard {
		return models.AgentVibeSession{}, false
	}
	if session.ID == "" {
		return models.AgentVibeSession{}, false
	}
	if !isSafeAgentProjectPath(session.ProjectPath) {
		return models.AgentVibeSession{}, false
	}
	// 探针会话排除：agent 自己的 CLI 能力探测以裸 "probe" 为唯一用户输入
	// headless 起跑，曾被扫描当成普通 CLI 会话导入手机列表（2026-09-23
	// vibe-on-phone-75 事故）。仅当首条用户输入恰为探针哨兵且没有后续用户
	// 消息时跳过——真实会话一旦有追问即不受影响。
	if firstUserPrompt == claudeEffortProbePrompt && userPromptCount <= 1 {
		return models.AgentVibeSession{}, false
	}
	// 第二返回值:UpdatedAt 是否来自 mtime 兜底(transcript 没有可用的消息
	// 时间戳,旧版 Claude Code 不写)。调用方用它给 freshness 打 provenance——
	// mtime 只证明"文件被摸过",不配参与活跃推进(2026-10-15 事故家族)。
	session.DisplayMessageCount = &displayCount
	session.Transcript, session.TranscriptPage = window.page(session.MessageCount, options.IncludePageMeta)
	if !lastMessageAt.IsZero() {
		session.UpdatedAt = lastMessageAt.UTC().Format(time.RFC3339)
		return session, false
	}
	// transcript 没有可用的消息时间戳（旧版 Claude Code 不写）：保留 mtime 兜底。
	session.UpdatedAt = fileUpdatedAt(path)
	return session, true
}

func normalizeAgentVibeSessionReadOptions(options agentVibeSessionReadOptions) agentVibeSessionReadOptions {
	if options.Limit <= 0 {
		options.Limit = agentVibeTranscriptMaxMessages
	}
	if options.Limit > agentVibeDetailMaxPageLimit {
		options.Limit = agentVibeDetailMaxPageLimit
	}
	options.BeforeMessageID = strings.TrimSpace(options.BeforeMessageID)
	options.BeforeTimestamp = normalizeAgentTime(options.BeforeTimestamp)
	return options
}

func newAgentVibeTranscriptWindow(options agentVibeSessionReadOptions) *agentVibeTranscriptWindow {
	return &agentVibeTranscriptWindow{
		limit:           options.Limit,
		beforeMessageID: options.BeforeMessageID,
		beforeTimestamp: options.BeforeTimestamp,
		messages:        make([]models.AgentVibeMessage, 0, options.Limit+1),
	}
}

func (window *agentVibeTranscriptWindow) add(message models.AgentVibeMessage) {
	if window == nil || window.limit <= 0 {
		return
	}
	if window.beforeMessageID != "" || window.beforeTimestamp != "" {
		if window.foundBefore {
			return
		}
		if window.beforeMessageID != "" && message.ID == window.beforeMessageID {
			window.foundBefore = true
			return
		}
		if window.beforeTimestamp != "" && compareRFC3339(message.Timestamp, window.beforeTimestamp) >= 0 {
			window.foundBefore = true
			return
		}
	}
	window.messages = append(window.messages, message)
	maxBuffered := window.limit + 1
	if len(window.messages) > maxBuffered {
		window.messages = window.messages[len(window.messages)-maxBuffered:]
	}
}

func (window *agentVibeTranscriptWindow) page(totalCount int, includeMeta bool) ([]models.AgentVibeMessage, *models.AgentVibeTranscriptPage) {
	if window == nil {
		return nil, nil
	}
	messages := window.messages
	hasMore := len(messages) > window.limit
	if hasMore {
		messages = messages[len(messages)-window.limit:]
	}
	out := append([]models.AgentVibeMessage(nil), messages...)
	if !includeMeta {
		return out, nil
	}
	page := &models.AgentVibeTranscriptPage{
		Limit:      window.limit,
		Count:      len(out),
		TotalCount: totalCount,
		HasMore:    hasMore,
		Order:      "asc",
	}
	if hasMore && len(out) > 0 {
		page.NextBeforeMessageID = out[0].ID
	}
	return out, page
}

// agentClaudeMessageView 是一行 jsonl 的 message 对象解析一次后的视图。
// content 只反序列化一次，文本提取与角色推导都从同一份结果取——替代历史上
// 每条消息各做一次 json.Marshal→Unmarshal 往返的实现（liang-dev 实测该往返
// 占冷扫描 32s 里的 ~40%，见 agentClaudeMessageView 行注释）。
type agentClaudeMessageView struct {
	Role    string
	Content interface{}
}

func parseAgentClaudeMessageView(raw json.RawMessage) (agentClaudeMessageView, bool) {
	if len(raw) == 0 {
		return agentClaudeMessageView{}, false
	}
	var payload struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return agentClaudeMessageView{}, false
	}
	var content interface{}
	if len(payload.Content) > 0 {
		if err := json.Unmarshal(payload.Content, &content); err != nil {
			content = nil
		}
	}
	return agentClaudeMessageView{Role: payload.Role, Content: content}, true
}

func claudeMessageTextFromView(view agentClaudeMessageView) string {
	return agentContentText(view.Content)
}

func inferAgentVibeRoleFromClaudeMessageView(view agentClaudeMessageView) string {
	explicitRole := normalizeAgentVibeRole(view.Role)
	contentRole := inferAgentVibeRoleFromContent(view.Content)
	if explicitRole == "assistant" && contentRole == "system" && agentContentHasPlainText(view.Content) {
		return "assistant"
	}
	return firstNonEmpty(contentRole, explicitRole)
}

func agentContentText(value interface{}) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case []interface{}:
		var parts []string
		for _, item := range typed {
			if text := agentContentText(item); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, " ")
	case map[string]interface{}:
		if text, ok := typed["text"].(string); ok && strings.TrimSpace(text) != "" {
			return strings.TrimSpace(text)
		}
		if text, ok := typed["content"].(string); ok && strings.TrimSpace(text) != "" {
			return strings.TrimSpace(text)
		}
		if nested, ok := typed["content"]; ok {
			return agentContentText(nested)
		}
		// 图片块占位（spec §3.3）：claude image block / codex input_image 没有
		// text 键，旧逻辑静默返回空串——纯图消息在 inventory 转录里整条消失。
		// 原生转录无可达 URL，phase 1 只落占位文本防丢行。
		if kind, _ := typed["type"].(string); kind == "image" || kind == "input_image" {
			return "[图片]"
		}
	default:
		return ""
	}
	return ""
}

func agentContentHasPlainText(value interface{}) bool {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed) != ""
	case []interface{}:
		for _, item := range typed {
			if agentContentHasPlainText(item) {
				return true
			}
		}
	case map[string]interface{}:
		itemType := strings.ToLower(strings.TrimSpace(fmt.Sprint(typed["type"])))
		switch itemType {
		case "text", "input_text", "output_text":
			if text, ok := typed["text"].(string); ok && strings.TrimSpace(text) != "" {
				return true
			}
			if content, ok := typed["content"]; ok {
				return agentContentHasPlainText(content)
			}
		case "tool_result", "tool_use", "server_tool_use":
			return false
		default:
			if content, ok := typed["content"]; ok {
				return agentContentHasPlainText(content)
			}
		}
	}
	return false
}

func normalizeAgentVibeRole(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "user", "human":
		return "user"
	case "assistant", "ai", "model":
		return "assistant"
	case "system", "developer", "tool", "function":
		return "system"
	default:
		return ""
	}
}

// isJunkAgentTitle reports whether text is a Claude Code meta wrapper rather
// than user-authored content. Transcripts routinely open with injected
// messages — local-command caveats, slash-command invocations, command
// output, system reminders — and 37% of this machine's transcripts had one as
// the first user turn. These must never become the conversation title (the
// phone list used to show them verbatim); skipping them lets the title fall
// to the first real user message, or stay empty so downstream placeholders
// apply.
// isClaudeSlashCommandRecord reports whether a user-type transcript record is
// slash-command plumbing rather than conversation: the local-command-caveat
// preamble and the <command-name>…</command-name> record Claude Code writes at
// the start of a post-/clear session (the /clear record lands in the NEW
// session file, so without this filter every cleared conversation opened with
// a stray "/clear" bubble on the phone).
func isClaudeSlashCommandRecord(text string) bool {
	// <command-message> 开头的行：部分 CLI 版本（2.1.156/2.1.280）写 /命令行
	// 以它开头且无 isMeta（评审语料 165 文件实锤 26 行），同属 slash 流水。
	return strings.HasPrefix(text, "<command-name>") ||
		strings.HasPrefix(text, "<command-message>") ||
		strings.HasPrefix(text, "<local-command-caveat>")
}

// isClaudeInjectedRecordText reports Claude-Code-injected user rows that some
// CLI builds write WITHOUT the isMeta flag: /command stdout echoes and
// system-reminder notes. Prefix-only on purpose — a genuine message that merely
// mentions these tags mid-sentence must survive.
func isClaudeInjectedRecordText(text string) bool {
	return strings.HasPrefix(text, "<local-command-stdout>") || strings.HasPrefix(text, "<system-reminder>")
}

// isClaudeAPIErrorRecord reports the assistant placeholder Claude Code writes
// into the jsonl when a turn FAILS at the transport layer (dead proxy /
// network refused / 5xx): the entire assistant record is CLI-generated error
// text, not model output. Prefix-only on purpose — a genuine reply that quotes
// "API Error" mid-sentence survives. These records are tool artifacts, not
// conversation: they must not become chat bubbles and must not advance the
// session's activity time (2026-10-15 incident: after liang-dev's local proxy
// died, a failed resume appended 12 api_error records + one final "API Error:
// Connection refused ..." assistant line whose timestamp floated a
// two-months-dead session back to the top of the phone's list).
func isClaudeAPIErrorRecord(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false
	}
	return strings.HasPrefix(strings.ToLower(trimmed), "api error")
}

// parseAgentRFC3339 decodes an RFC3339 timestamp into UTC time, zero on
// failure — used where a time.Time (freshness map) is built from the
// reader's string UpdatedAt.
func parseAgentRFC3339(value string) time.Time {
	if parsed, err := time.Parse(time.RFC3339, normalizeAgentTime(value)); err == nil {
		return parsed
	}
	return time.Time{}
}

func isJunkAgentTitle(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" {
		return true
	}
	for _, marker := range []string{
		"<local-command-caveat>",
		"<command-name>",
		"<command-message>",
		"<command-args>",
		"<local-command-stdout>",
		"<system-reminder>",
	} {
		if strings.Contains(t, marker) {
			return true
		}
	}
	return false
}

func truncateAgentText(value string, max int) string {
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if max <= 0 || len(runes) <= max {
		return value
	}
	return strings.TrimSpace(string(runes[:max]))
}

func isSafeAgentProjectPath(path string) bool {
	path = cleanAgentProjectPath(path)
	if path == "" {
		return false
	}
	if path == filepath.Clean(string(filepath.Separator)) {
		return false
	}
	if home := agentHome(); home != "" {
		homeCleaned := filepath.Clean(home)
		if path == homeCleaned {
			return false
		}
		// ~/Library holds per-app data containers (design tools, IDEs, storage
		// backends) rather than code. Apps like Open Design drive Claude Code with
		// cwd pointing at their internal per-document folders under here, which would
		// otherwise surface as bogus UUID-named projects.
		libraryRoot := filepath.Join(homeCleaned, "Library")
		if path == libraryRoot || strings.HasPrefix(path, libraryRoot+string(filepath.Separator)) {
			return false
		}
	}
	// Anything inside (or equal to) a macOS app bundle — a component whose name ends
	// in ".app" — is the application's own resource tree, not a standalone project.
	if isAgentPathInsideAppBundle(path) {
		return false
	}
	return true
}

// isAgentPathInsideAppBundle reports whether any component of path is a macOS app
// bundle (a directory whose name ends in ".app"). Such paths live inside the app's
// bundled resource tree (e.g. /Applications/Foo.app/Contents/Resources/...), not a
// user project, so they are excluded from reported projects.
func isAgentPathInsideAppBundle(path string) bool {
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if part != "" && strings.HasSuffix(part, ".app") {
			return true
		}
	}
	return false
}

func findRecentAgentFiles(root string, pattern string, limit int) []string {
	files, _, _ := findRecentAgentFilesWithStats(root, pattern, limit)
	return files
}

// findRecentAgentFilesWithStats is findRecentAgentFiles plus visibility into
// what the recency cap and walk budget threw away, so silent truncation of
// the phone-visible session list becomes observable.
func findRecentAgentFilesWithStats(root string, pattern string, limit int) ([]string, int, bool) {
	if limit <= 0 {
		limit = agentVibeSessionFileScanLimit
	}
	candidates := make([]agentRecentFileCandidate, 0, minInt(limit, 64))
	stack := []string{root}
	startedAt := time.Now()
	visitedEntries := 0
	totalMatched := 0
	walkTruncated := false
	for len(stack) > 0 {
		if shouldStopAgentRecentFileWalk(startedAt, visitedEntries) {
			walkTruncated = true
			break
		}
		dir := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		sort.Slice(entries, func(i, j int) bool {
			return entries[i].Name() < entries[j].Name()
		})
		for _, entry := range entries {
			visitedEntries++
			if shouldStopAgentRecentFileWalk(startedAt, visitedEntries) {
				walkTruncated = true
				break
			}
			path := filepath.Join(dir, entry.Name())
			if entry.IsDir() {
				if shouldSkipAgentRecentFileDir(entry.Name()) {
					continue
				}
				stack = append(stack, path)
				continue
			}
			ok, err := filepath.Match(pattern, entry.Name())
			if err != nil || !ok {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				continue
			}
			totalMatched++
			addAgentRecentFileCandidate(&candidates, agentRecentFileCandidate{path: path, modTime: info.ModTime()}, limit)
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].modTime.After(candidates[j].modTime)
	})
	out := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		out = append(out, candidate.path)
	}
	return out, totalMatched - len(out), walkTruncated
}

func addAgentRecentFileCandidate(candidates *[]agentRecentFileCandidate, next agentRecentFileCandidate, limit int) {
	if limit <= 0 || len(*candidates) < limit {
		*candidates = append(*candidates, next)
		return
	}
	oldest := 0
	for i := 1; i < len(*candidates); i++ {
		if (*candidates)[i].modTime.Before((*candidates)[oldest].modTime) {
			oldest = i
		}
	}
	if next.modTime.After((*candidates)[oldest].modTime) {
		(*candidates)[oldest] = next
	}
}

func shouldStopAgentRecentFileWalk(startedAt time.Time, visitedEntries int) bool {
	if agentRecentFileWalkMaxEntries > 0 && visitedEntries >= agentRecentFileWalkMaxEntries {
		return true
	}
	return agentRecentFileWalkMaxDuration > 0 && time.Since(startedAt) >= agentRecentFileWalkMaxDuration
}

func shouldSkipAgentRecentFileDir(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case ".git", "node_modules", ".next", "dist", "build", "target", ".cache", ".venv", "vendor",
		"coverage", ".turbo", ".parcel-cache", ".pytest_cache", ".mypy_cache", ".ruff_cache",
		".gradle", ".idea", ".dart_tool", ".serverless", ".terraform", ".pnpm-store", ".yarn",
		"deriveddata", "tmp", "temp",
		// Claude stores subagent transcripts under <project>/subagents/; they are
		// not project sessions and must be skipped BEFORE the top-N selection, not
		// filtered after (2026-10-12 liang-dev RCA: 1263 of 1333 jsonl were
		// subagents, crowding a real project transcript (#542 by mtime) out of the
		// 120-slot window so its directory never entered the discovered list).
		"subagents":
		return true
	default:
		return false
	}
}

func readRecentAgentJSONLLines(path string, maxLines int, maxBytes int64) [][]byte {
	if maxLines <= 0 {
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil
	}
	if maxBytes <= 0 {
		maxBytes = agentVibeIndexMaxBytes
	}
	start := int64(0)
	if info.Size() > maxBytes {
		start = info.Size() - maxBytes
	}
	if _, err := file.Seek(start, io.SeekStart); err != nil {
		return nil
	}
	raw, err := io.ReadAll(file)
	if err != nil {
		return nil
	}
	if start > 0 {
		if newline := bytes.IndexByte(raw, '\n'); newline >= 0 {
			raw = raw[newline+1:]
		}
	}
	parts := bytes.Split(raw, []byte("\n"))
	lines := make([][]byte, 0, minInt(maxLines, len(parts)))
	for i := len(parts) - 1; i >= 0 && len(lines) < maxLines; i-- {
		line := bytes.TrimSpace(parts[i])
		if len(line) == 0 {
			continue
		}
		lines = append(lines, line)
	}
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	return lines
}

// forEachAgentSessionJSONLLine 按行流式交付 path 的内容，替代两个 vibe session
// 读取器里原先的 bufio.Scanner（1MB 行上限 + 从不检查 scanner.Err()，第一条
// 超长行就静默终止整个扫描——2026-09-27 liang-dev 会话 3d06bb04 事故根因）。
// 契约与 scanner.Scan()/Bytes() 对齐：
//   - 行不带结尾 "\n"（CRLF 文件的 "\r" 也去掉）
//   - 传给 visit 的切片只在下一次 visit 前有效（调用方立刻 json.Unmarshal，不留引用）
//   - 末行无换行符照常交付
//   - 超过 maxLineBytes 的行跳过：不解析、不占消息索引位（类型不可知）、每文件
//     只 Warn 一次，后续行照常读取——绝不因单条病态行冻结整个会话
//   - visit 返回 false 提前终止（sidechain / ScanDirs 早退路径）
//
// 返回跳过的超长行数（生产调用方忽略；测试用作告警断言代理——services 包没有
// logger 测试钩子）。ReadSlice 累积的 happy path 与 Scanner 一样零新分配；
// 病态行排水后释放大缓冲，峰值内存 ≈ 最大单行且被 maxLineBytes 强制封顶。
func forEachAgentSessionJSONLLine(path string, maxLineBytes int, visit func(line []byte) bool) int {
	if maxLineBytes <= 0 {
		maxLineBytes = agentVibeJSONLMaxLineBytes
	}
	file, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer file.Close()
	reader := bufio.NewReaderSize(file, 64*1024)
	var buf []byte // 当前累积行；排水超长行期间为 nil
	over, warned, skipped, lineNo := false, false, 0, 0
	for {
		chunk, readErr := reader.ReadSlice('\n')
		if len(chunk) > 0 && !over {
			// 行内容 cap 字节 + "\n" = cap+1 原始字节，恰好允许交付；
			// cap+1 内容 + "\n" 才触发跳过。
			if len(buf)+len(chunk) > maxLineBytes+1 {
				over = true
				buf = nil
			} else {
				buf = append(buf, chunk...)
			}
		}
		if readErr == bufio.ErrBufferFull {
			continue // 行跨多个读缓冲，继续排水
		}
		if len(chunk) > 0 || over || len(buf) > 0 {
			lineNo++
		}
		if over {
			skipped++
			if !warned {
				warned = true
				logger.Warn(fmt.Sprintf("[AGENT-INVENTORY] jsonl_line_skipped_too_long path=%s line=%d cap=%d", path, lineNo, maxLineBytes))
			}
		} else {
			line := bytes.TrimSuffix(bytes.TrimSuffix(buf, []byte("\n")), []byte("\r"))
			if len(line) > 0 && !visit(line) {
				return skipped // 调用方早退；文件由 defer 关闭
			}
		}
		over = false
		if cap(buf) > 1<<20 {
			buf = nil // monster 行之后释放，避免在 5.7MB 文件上长期占着大缓冲
		} else {
			buf = buf[:0]
		}
		if readErr != nil {
			break // io.EOF 正常收尾；真实读错误与旧代码一致地静默结束
		}
	}
	return skipped
}

func cleanAgentProjectPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if expanded, err := cache.ExpandHomePath(path); err == nil {
		path = expanded
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	return filepath.Clean(path)
}

func agentProjectName(path string) string {
	if path = strings.TrimSpace(path); path == "" {
		return "Unknown"
	}
	if base := filepath.Base(path); base != "." && base != string(filepath.Separator) {
		return base
	}
	return path
}

func detectAgentProjectLanguage(path string) string {
	checks := []struct {
		file     string
		language string
	}{
		{"go.mod", "Go"},
		{"package.json", "JavaScript"},
		{"Cargo.toml", "Rust"},
		{"pyproject.toml", "Python"},
		{"pubspec.yaml", "Dart"},
		{"composer.json", "PHP"},
	}
	for _, check := range checks {
		if fileExists(filepath.Join(path, check.file)) {
			return check.language
		}
	}
	return ""
}

func detectAgentPackageManager(path string) string {
	checks := []struct {
		file    string
		manager string
	}{
		{"pnpm-lock.yaml", "pnpm"},
		{"yarn.lock", "yarn"},
		{"package-lock.json", "npm"},
		{"bun.lockb", "bun"},
		{"go.mod", "go"},
		{"Cargo.lock", "cargo"},
		{"poetry.lock", "poetry"},
		{"composer.lock", "composer"},
	}
	for _, check := range checks {
		if fileExists(filepath.Join(path, check.file)) {
			return check.manager
		}
	}
	return ""
}

func readGitHeadBranch(projectPath string) string {
	raw, err := os.ReadFile(filepath.Join(projectPath, ".git", "HEAD"))
	if err != nil {
		return ""
	}
	text := strings.TrimSpace(string(raw))
	const prefix = "ref: refs/heads/"
	if strings.HasPrefix(text, prefix) {
		return strings.TrimPrefix(text, prefix)
	}
	return ""
}

func fileExists(path string) bool {
	stat, err := os.Stat(path)
	return err == nil && !stat.IsDir()
}

func isDir(path string) bool {
	stat, err := os.Stat(path)
	return err == nil && stat.IsDir()
}

func stableAgentID(prefix string, value string) string {
	sum := sha1.Sum([]byte(value))
	return fmt.Sprintf("%s_%x", prefix, sum[:8])
}

func normalizeAgentTime(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if parsed, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return parsed.UTC().Format(time.RFC3339)
	}
	if parsed, err := time.Parse(time.RFC3339, value); err == nil {
		return parsed.UTC().Format(time.RFC3339)
	}
	return value
}

func fileUpdatedAt(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return info.ModTime().UTC().Format(time.RFC3339)
}

// codexRolloutFileTime 是 codex 会话的活性钟兼同 ID 合并的胜者钟:源 rollout
// 文件的 mtime(最后写入时刻)。文件名内嵌时间戳是会话起点,resumed 会话可能
// 起点很老而仍在写——活性必须看 mtime,不看文件名。stat 失败返回零值(无活性
// 信号,不参与升级)。
func codexRolloutFileTime(path string) time.Time {
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

func compareRFC3339(a string, b string) int {
	ta, errA := time.Parse(time.RFC3339, a)
	tb, errB := time.Parse(time.RFC3339, b)
	if errA != nil || errB != nil {
		return strings.Compare(a, b)
	}
	if ta.After(tb) {
		return 1
	}
	if ta.Before(tb) {
		return -1
	}
	return 0
}
