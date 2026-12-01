package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nextlevelbuilder/goclaw/internal/cache"
	"github.com/nextlevelbuilder/goclaw/internal/store"
)

// ownerOnlyStore mirrors the rows the owner of a bot sets for a config type:
// "scope=* user=* deny" plus "scope=* user=<owner> allow".
type ownerOnlyStore struct {
	store.ConfigPermissionStore
	owner string
}

func (s ownerOnlyStore) PermissionVerdictAny(_ context.Context, _ uuid.UUID, _, _ string, userIDs []string) (store.PermissionVerdict, error) {
	if slices.Contains(userIDs, s.owner) {
		return store.PermissionAllow, nil
	}
	return store.PermissionDeny, nil
}

func (s ownerOnlyStore) List(_ context.Context, _ uuid.UUID, configType, _ string) ([]store.ConfigPermission, error) {
	if configType == store.ConfigTypeWildcard {
		return nil, nil
	}
	return []store.ConfigPermission{
		{Scope: "*", ConfigType: configType, UserID: "*", Permission: "deny"},
		{Scope: "*", ConfigType: configType, UserID: s.owner, Permission: "allow"},
	}, nil
}

// rowsStore answers List from fixed rows (exact config type match, as the
// real stores do) and lets everything through the change gates.
type rowsStore struct {
	store.ConfigPermissionStore
	rows []store.ConfigPermission
}

func (s rowsStore) PermissionVerdictAny(context.Context, uuid.UUID, string, string, []string) (store.PermissionVerdict, error) {
	return store.PermissionAllow, nil
}

func (s rowsStore) List(_ context.Context, _ uuid.UUID, configType, _ string) ([]store.ConfigPermission, error) {
	var out []store.ConfigPermission
	for _, r := range s.rows {
		if r.ConfigType == configType {
			out = append(out, r)
		}
	}
	return out, nil
}

func TestWildcardRulesNeverMakeSomeoneTheOwner(t *testing.T) {
	staff := directChat("111")
	cases := map[string][]store.ConfigPermission{
		"cron * * allow":     {{Scope: "*", ConfigType: "cron", UserID: "*", Permission: "allow"}},
		"* * * allow":        {{Scope: "*", ConfigType: "*", UserID: "*", Permission: "allow"}},
		"* <person> * allow": {{Scope: "*", ConfigType: "*", UserID: "111", Permission: "allow"}},
		"group-only allow":   {{Scope: "group:*", ConfigType: "cron", UserID: "111", Permission: "allow"}},
	}
	for name, rows := range cases {
		if store.CallerHoldsDirectGrant(staff, rowsStore{rows: rows}, store.ConfigTypeCron) {
			t.Errorf("%s: must not widen reach", name)
		}
	}
	named := []store.ConfigPermission{{Scope: "agent", ConfigType: "cron", UserID: "111", Permission: "allow"}}
	if !store.CallerHoldsDirectGrant(staff, rowsStore{rows: named}, store.ConfigTypeCron) {
		t.Error("an allow naming the person must count")
	}
	withDeny := append(named, store.ConfigPermission{Scope: "*", ConfigType: "*", UserID: "111", Permission: "deny"})
	if store.CallerHoldsDirectGrant(staff, rowsStore{rows: withDeny}, store.ConfigTypeCron) {
		t.Error("an individual deny must win")
	}
	if store.CallerHoldsDirectGrant(store.WithSenderID(staff, "subagent:x"), rowsStore{rows: named}, store.ConfigTypeCron) {
		t.Error("a synthetic sender must never widen reach")
	}
}

const ownerUID = "5960263121546564835"

var ownerTestAgentID = uuid.New()

func directChat(sender string) context.Context {
	ctx := store.WithAgentID(store.WithTenantID(context.Background(), store.MasterTenantID), ownerTestAgentID)
	ctx = store.WithUserID(ctx, "HS-"+sender)
	return store.WithSenderID(ctx, sender)
}

func groupChat(sender string) context.Context {
	ctx := store.WithAgentID(store.WithTenantID(context.Background(), store.MasterTenantID), ownerTestAgentID)
	ctx = store.WithUserID(ctx, "group:zlkhoitam:42")
	return store.WithSenderID(ctx, sender)
}

func TestCallerHoldsDirectGrantNeedsANamedRuleInADirectChat(t *testing.T) {
	ps := ownerOnlyStore{owner: ownerUID}
	cases := []struct {
		name string
		ctx  context.Context
		want bool
	}{
		{"owner in a direct chat", directChat(ownerUID), true},
		{"owner in a group", groupChat(ownerUID), false},
		{"someone else in a direct chat", directChat("111"), false},
		{"background run", store.WithAgentID(context.Background(), uuid.New()), false},
		{"synthetic sender", directChat("system:heartbeat"), false},
	}
	for _, c := range cases {
		if got := store.CallerHoldsDirectGrant(c.ctx, ps, store.ConfigTypeCron); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
	if store.CallerHoldsDirectGrant(directChat(ownerUID), nil, store.ConfigTypeCron) {
		t.Error("no permission store must grant nothing")
	}
}

// scopedCronStore filters ListJobs by user like the real stores do and
// remembers the last patch.
type scopedCronStore struct {
	*testCronStore
	lastPatch store.CronJobPatch
}

func (s *scopedCronStore) ListJobs(_ context.Context, _ bool, _ string, userID string) []store.CronJob {
	var jobs []store.CronJob
	for _, job := range s.jobs {
		if userID == "" || job.UserID == userID {
			jobs = append(jobs, *job)
		}
	}
	return jobs
}

func (s *scopedCronStore) UpdateJob(ctx context.Context, jobID string, patch store.CronJobPatch) (*store.CronJob, error) {
	s.lastPatch = patch
	return s.testCronStore.UpdateJob(ctx, jobID, patch)
}

func (s *scopedCronStore) GetRunLog(_ context.Context, jobID string, _, _ int) ([]store.CronRunLogEntry, int) {
	if jobID == "" {
		return []store.CronRunLogEntry{{JobID: "every-job-of-the-tenant"}}, 1
	}
	return []store.CronRunLogEntry{{JobID: jobID, Summary: "ads numbers"}}, 1
}

func TestCronRunsWithoutJobOnlyShowVisibleJobs(t *testing.T) {
	tool, _ := newOwnerCronTool()
	res := tool.Execute(directChat("111"), map[string]any{"action": "runs"})
	if strings.Contains(res.ForLLM, "ads numbers") || strings.Contains(res.ForLLM, "every-job-of-the-tenant") {
		t.Fatalf("staff must not read other jobs' runs: %s", res.ForLLM)
	}
	res = tool.Execute(directChat(ownerUID), map[string]any{"action": "runs"})
	if !strings.Contains(res.ForLLM, "job-ads") || strings.Contains(res.ForLLM, "every-job-of-the-tenant") {
		t.Fatalf("owner must see this agent's job runs only: %s", res.ForLLM)
	}
}

func newOwnerCronTool() (*CronTool, *scopedCronStore) {
	cs := &scopedCronStore{testCronStore: newTestCronStore(&store.CronJob{ID: "job-ads", Name: "bao-cao-ads-theo-gio", UserID: "system", AgentID: ownerTestAgentID.String()})}
	tool := NewCronTool(cs)
	tool.SetConfigPermStore(ownerOnlyStore{owner: ownerUID})
	return tool, cs
}

func TestOwnerSeesAndPausesJobsSetUpFromTheDashboard(t *testing.T) {
	tool, cs := newOwnerCronTool()
	owner := directChat(ownerUID)

	res := tool.Execute(owner, map[string]any{"action": "list", "includeDisabled": true})
	var listed struct{ Count int }
	if err := json.Unmarshal([]byte(res.ForLLM), &listed); err != nil || listed.Count != 1 {
		t.Fatalf("owner must see the system job, got %s", res.ForLLM)
	}

	// The description used to advertise "disabled"; it must actually pause.
	res = tool.Execute(owner, map[string]any{"action": "update", "jobId": "job-ads", "patch": map[string]any{"disabled": true}})
	if res.IsError {
		t.Fatalf("owner must be able to pause the job: %s", res.ForLLM)
	}
	if cs.lastPatch.Enabled == nil || *cs.lastPatch.Enabled {
		t.Fatalf("patch must set enabled=false, got %+v", cs.lastPatch.Enabled)
	}

	res = tool.Execute(owner, map[string]any{"action": "update", "jobId": "job-ads", "patch": map[string]any{"enabled": true}})
	if res.IsError || cs.lastPatch.Enabled == nil || !*cs.lastPatch.Enabled {
		t.Fatalf("owner must be able to resume the job: %s", res.ForLLM)
	}
}

func TestOthersStillOnlySeeTheirOwnJobs(t *testing.T) {
	tool, cs := newOwnerCronTool()

	// The owner in a group: replies are read by every member, so no widening.
	res := tool.Execute(groupChat(ownerUID), map[string]any{"action": "list"})
	if strings.Contains(res.ForLLM, "bao-cao-ads") {
		t.Fatalf("group list must not show the owner's jobs: %s", res.ForLLM)
	}

	staff := directChat("111")
	if res := tool.Execute(staff, map[string]any{"action": "list"}); strings.Contains(res.ForLLM, "bao-cao-ads") {
		t.Fatalf("staff must not see the system job: %s", res.ForLLM)
	}
	res = tool.Execute(staff, map[string]any{"action": "update", "jobId": "job-ads", "patch": map[string]any{"enabled": false}})
	if !res.IsError {
		t.Fatal("staff must not be able to pause the job")
	}
	if cs.updateCnt != 0 {
		t.Fatalf("UpdateJob called %d times for a refused caller", cs.updateCnt)
	}
}

func TestCronPatchThatChangesNothingIsRefused(t *testing.T) {
	tool, cs := newOwnerCronTool()
	res := tool.Execute(directChat(ownerUID), map[string]any{"action": "update", "jobId": "job-ads", "patch": map[string]any{"paused": true}})
	if !res.IsError || !strings.Contains(res.ForLLM, "changes nothing") {
		t.Fatalf("a patch with no known field must be refused, got %s", res.ForLLM)
	}
	if cs.updateCnt != 0 {
		t.Fatal("a no-op patch must not reach the store")
	}
}

// memStub is an in-memory MemoryStore for the memory gate.
type memStub struct {
	store.MemoryStore
	docs    map[string]string
	indexed []string
}

func (m *memStub) GetDocument(_ context.Context, _, _, path string) (string, error) {
	if c, ok := m.docs[path]; ok {
		return c, nil
	}
	return "", os.ErrNotExist
}

func (m *memStub) PutDocument(_ context.Context, _, _, path, content string) error {
	m.docs[path] = content
	return nil
}

func (m *memStub) IndexDocument(_ context.Context, _, _, path string) error {
	m.indexed = append(m.indexed, path)
	return nil
}

func TestOnlyTheOwnerChangesSharedKnowledge(t *testing.T) {
	ms := &memStub{docs: map[string]string{
		"memory/bai-hoc.md":   "BH-001",
		"memory/cho-duyet.md": "CD-001 from someone",
	}}
	mi := NewMemoryInterceptor(ms, "/ws")
	mi.SetConfigPermStore(ownerOnlyStore{owner: ownerUID})
	leader := directChat("222")

	// Curated knowledge and lessons: refused, pointed at the review queue.
	for _, p := range []string{"memory/bai-hoc.md", "memory/kien-thuc-moi.md", "MEMORY.md"} {
		_, err := mi.WriteFile(leader, p, "new fact", false)
		if err == nil || !strings.Contains(err.Error(), MemoryReviewQueuePath) {
			t.Fatalf("%s: a non-owner write must be refused with a pointer to the queue, got %v", p, err)
		}
	}
	if ms.docs["memory/bai-hoc.md"] != "BH-001" {
		t.Fatal("refused write must not change the lesson file")
	}

	// The queue: append yes, rewriting what is there no.
	if _, err := mi.WriteFile(leader, MemoryReviewQueuePath, "CD-002 from the leader", true); err != nil {
		t.Fatalf("appending a proposal must work: %v", err)
	}
	if _, err := mi.WriteFile(leader, MemoryReviewQueuePath, "wiped", false); err == nil {
		t.Fatal("a non-owner must not rewrite the queue")
	}
	if !strings.Contains(ms.docs[MemoryReviewQueuePath], "CD-001") {
		t.Fatal("existing proposals must survive")
	}
	if slices.Contains(ms.indexed, MemoryReviewQueuePath) {
		t.Fatal("the review queue must stay out of the search index")
	}

	// Logs configured as append-only (unanswered questions…) stay open too.
	ms.docs["memory/cau-hoi-chua-tra-loi.md"] = "Q1"
	if _, err := mi.WriteFile(leader, "memory/cau-hoi-chua-tra-loi.md", "Q2", true); err == nil {
		t.Fatal("an unconfigured log must be closed")
	}
	mi.SetAppendOnlyPaths([]string{" memory/cau-hoi-chua-tra-loi.md", "", "memory/mau-thuan-*.md"})
	if _, err := mi.WriteFile(leader, "memory/cau-hoi-chua-tra-loi.md", "Q2", true); err != nil {
		t.Fatalf("configured log must take appends: %v", err)
	}
	if _, err := mi.WriteFile(leader, "memory/mau-thuan-du-lieu.md", "M1", true); err != nil {
		t.Fatalf("glob must match: %v", err)
	}
	if _, err := mi.WriteFile(leader, "memory/cau-hoi-chua-tra-loi.md", "wiped", false); err == nil {
		t.Fatal("configured log must stay append-only for non-owners")
	}

	// Daily notes written by the memory flush stay open, append-only.
	if _, err := mi.WriteFile(leader, "memory/2026-11-17.md", "note", true); err != nil {
		t.Fatalf("daily note append must work for everyone: %v", err)
	}
	if _, err := mi.WriteFile(leader, "memory/2026-11-17-chinh-sach-gia.md", "fake price", true); err == nil {
		t.Fatal("a dated name with a free suffix must not pass as a daily note")
	}

	// The owner writes knowledge directly, and it is indexed.
	if _, err := mi.WriteFile(directChat(ownerUID), "memory/kien-thuc-moi.md", "approved fact", false); err != nil {
		t.Fatalf("owner write must work: %v", err)
	}
	if !slices.Contains(ms.indexed, "memory/kien-thuc-moi.md") {
		t.Fatal("approved knowledge must be indexed")
	}

	// Background runs (consolidation, cron) are not people and keep writing.
	if _, err := mi.WriteFile(store.WithAgentID(context.Background(), uuid.New()), "memory/bai-hoc.md", "BH-002", false); err != nil {
		t.Fatalf("background run must not be blocked: %v", err)
	}
}

// ctxFileStore keeps agent-level context files in memory.
type ctxFileStore struct {
	store.AgentStore
	files map[string]string
}

func (s *ctxFileStore) GetAgentContextFiles(_ context.Context, _ uuid.UUID) ([]store.AgentContextFileData, error) {
	var out []store.AgentContextFileData
	for name, content := range s.files {
		out = append(out, store.AgentContextFileData{FileName: name, Content: content})
	}
	return out, nil
}

func (s *ctxFileStore) SetAgentContextFile(_ context.Context, _ uuid.UUID, name, content string) error {
	s.files[name] = content
	return nil
}

func TestOwnerEditsPredefinedRulesFromADirectChatWithABackup(t *testing.T) {
	ws, backups := t.TempDir(), t.TempDir()
	as := &ctxFileStore{files: map[string]string{"AGENTS.md": "rules v1"}}
	b := NewContextFileInterceptor(as, ws,
		cache.NewInMemoryCache[[]store.AgentContextFileData](),
		cache.NewInMemoryCache[[]store.AgentContextFileData](),
	)
	b.SetConfigPermStore(ownerOnlyStore{owner: ownerUID})
	b.SetBackupDir(backups)

	predefined := func(ctx context.Context) context.Context {
		return store.WithAgentKey(store.WithAgentType(WithToolWorkspace(ctx, ws), store.AgentTypePredefined), "khoi-tam")
	}

	if _, err := b.WriteFile(predefined(groupChat(ownerUID)), "AGENTS.md", "rules from a group"); err == nil {
		t.Fatal("rules must not be editable from a group, even by the owner")
	}
	if _, err := b.WriteFile(predefined(directChat("111")), "AGENTS.md", "rules from staff"); err == nil {
		t.Fatal("staff must not edit the rules")
	}

	if _, err := b.WriteFile(predefined(directChat(ownerUID)), "AGENTS.md", "rules v2"); err != nil {
		t.Fatalf("owner edit from a direct chat must work: %v", err)
	}
	if as.files["AGENTS.md"] != "rules v2" {
		t.Fatalf("rules not updated: %q", as.files["AGENTS.md"])
	}
	if _, err := b.WriteFile(predefined(directChat(ownerUID)), "AGENTS.md", "rules v3"); err != nil {
		t.Fatalf("second owner edit: %v", err)
	}
	copies, _ := filepath.Glob(filepath.Join(backups, "khoi-tam", "AGENTS.md.*"))
	if len(copies) != 2 {
		t.Fatalf("want two backups (one per edit, even within a second), got %v", copies)
	}
	if old, _ := os.ReadFile(copies[0]); string(old) != "rules v1" {
		t.Fatalf("first backup must hold v1, got %q", old)
	}
	if inWS, _ := filepath.Glob(filepath.Join(ws, "*", "AGENTS.md.*")); len(inWS) != 0 {
		t.Fatalf("backups must stay out of the agent workspace: %v", inWS)
	}
}

func TestPruneContextBackupsKeepsTheNewest(t *testing.T) {
	dir := t.TempDir()
	for i := range maxContextBackups + 3 {
		name := filepath.Join(dir, "AGENTS.md.20261117-"+strings.Repeat("0", 4)+string(rune('A'+i)))
		if err := os.WriteFile(name, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pruneContextBackups(dir, "AGENTS.md")
	left, _ := filepath.Glob(filepath.Join(dir, "AGENTS.md.*"))
	if len(left) != maxContextBackups {
		t.Fatalf("want %d copies left, got %d", maxContextBackups, len(left))
	}
	if _, err := os.Stat(filepath.Join(dir, "AGENTS.md.20261117-0000A")); !os.IsNotExist(err) {
		t.Fatal("the oldest copy must be the one removed")
	}
}

func TestSkillToolsRefuseEveryoneButTheOwner(t *testing.T) {
	ps := ownerOnlyStore{owner: ownerUID}
	sm := NewSkillManageTool(nil, t.TempDir(), t.TempDir(), nil)
	sm.SetConfigPermStore(ps)
	pub := NewPublishSkillTool(nil, t.TempDir(), t.TempDir(), nil)
	pub.SetConfigPermStore(ps)

	staff := directChat("111")
	if res := sm.Execute(staff, map[string]any{"action": "create", "content": "---\nname: x\n---\n"}); !res.IsError || !strings.Contains(res.ForLLM, "only the owner") {
		t.Fatalf("skill_manage must refuse staff, got %s", res.ForLLM)
	}
	if res := pub.Execute(staff, map[string]any{"path": "skills/x"}); !res.IsError || !strings.Contains(res.ForLLM, "only the owner") {
		t.Fatalf("publish_skill must refuse staff, got %s", res.ForLLM)
	}
	if res := sm.Execute(groupChat("222"), map[string]any{"action": "delete", "slug": "x"}); !res.IsError {
		t.Fatal("skill_manage must refuse a leader in a group")
	}
	granted, other := uuid.New(), uuid.New()
	sm.skills = &grantsStub{granted: map[uuid.UUID][]uuid.UUID{granted: {ownerTestAgentID}, other: {uuid.New()}}}
	if !sm.canManage(directChat(ownerUID), &store.SkillInfo{ID: granted.String(), Slug: "bao-cao-ads"}) {
		t.Fatal("the owner must manage this agent's skills installed from the dashboard")
	}
	if sm.canManage(directChat(ownerUID), &store.SkillInfo{ID: other.String(), Slug: "someone-elses"}) {
		t.Fatal("the owner grant must not reach skills of other agents")
	}
}

type grantsStub struct {
	store.SkillManageStore
	granted map[uuid.UUID][]uuid.UUID
}

func (g *grantsStub) GetSkillOwnerIDBySlug(context.Context, string) (string, bool) { return "system", true }

func (g *grantsStub) AgentCanManageSkill(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return false, nil
}

func (g *grantsStub) ListAgentGrantsForSkill(_ context.Context, skillID uuid.UUID) ([]store.SkillAgentGrantInfo, error) {
	var out []store.SkillAgentGrantInfo
	for _, a := range g.granted[skillID] {
		out = append(out, store.SkillAgentGrantInfo{AgentID: a})
	}
	return out, nil
}
