package store_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"devyn/backend/internal/store"
)

func newDB(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestAccountCRUD(t *testing.T) {
	db := newDB(t)
	ctx := context.Background()

	acc, err := db.CreateAccount(ctx, store.Account{Name: "Main", Phone: "+84900000000", Status: "pending"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if acc.ID == 0 {
		t.Fatal("expected id")
	}

	list, err := db.ListAccounts(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %v, %v", list, err)
	}

	if err := db.UpdateAccountAuth(ctx, acc.ID, "sess-1", "online", "devyn", 99, ""); err != nil {
		t.Fatalf("update: %v", err)
	}
	list, _ = db.ListAccounts(ctx)
	if list[0].SessionID != "sess-1" || list[0].Status != "online" || list[0].TGUserID != 99 {
		t.Fatalf("after update: %+v", list[0])
	}

	if err := db.DeleteAccount(ctx, acc.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := db.DeleteAccount(ctx, acc.ID); err != store.ErrNotFound {
		t.Fatalf("second delete err = %v, want ErrNotFound", err)
	}
}

func TestChannelUniqueness(t *testing.T) {
	db := newDB(t)
	ctx := context.Background()

	if _, err := db.CreateChannel(ctx, store.Channel{Name: "IT", Ref: "@itviet", Kind: "group"}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := db.CreateChannel(ctx, store.Channel{Name: "Dup", Ref: "@itviet", Kind: "group"}); err == nil {
		t.Fatal("expected unique violation")
	}
}

func TestCreateChannelPersistsResolvedFields(t *testing.T) {
	db := newDB(t)
	ctx := context.Background()

	created, err := db.CreateChannel(ctx, store.Channel{
		Name: "IT Việt", Ref: "@itviet", Kind: "channel", Status: "resolved", MemberCount: 4321,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.MemberCount != 4321 {
		t.Fatalf("returned memberCount = %d, want 4321", created.MemberCount)
	}
	if created.CheckedAt == 0 {
		t.Fatal("resolved channel should record checked_at")
	}

	list, err := db.ListChannels(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("channels = %d, want 1", len(list))
	}
	if list[0].MemberCount != 4321 || list[0].Status != "resolved" || list[0].Kind != "channel" {
		t.Fatalf("persisted channel = %+v", list[0])
	}

	unknown, err := db.CreateChannel(ctx, store.Channel{Name: "Raw", Ref: "@raw", Kind: "group"})
	if err != nil {
		t.Fatalf("create unknown: %v", err)
	}
	if unknown.CheckedAt != 0 {
		t.Fatalf("unresolved channel checked_at = %d, want 0", unknown.CheckedAt)
	}
}

func TestJobLifecycle(t *testing.T) {
	db := newDB(t)
	ctx := context.Background()

	job, err := db.CreateJob(ctx, store.Job{
		AccountID: 1,
		Source:    "@src",
		Mode:      "last",
		FetchLast: 2,
		Options:   store.JobOptions{DelaySecs: 3, Silent: true},
		Targets:   []store.JobTarget{{Target: "@a"}, {Target: "@b"}},
	})
	if err != nil {
		t.Fatalf("create job: %v", err)
	}
	if job.Total != 2 || job.Status != store.JobPending {
		t.Fatalf("job = %+v", job)
	}

	pending, err := db.NextPendingJob(ctx)
	if err != nil {
		t.Fatalf("next pending: %v", err)
	}
	if pending.ID != job.ID {
		t.Fatalf("pending id = %d, want %d", pending.ID, job.ID)
	}

	if err := db.MarkJobRunning(ctx, job.ID, "devyn-1"); err != nil {
		t.Fatalf("mark running: %v", err)
	}
	if err := db.SetJobProgress(ctx, job.ID, 1, 0); err != nil {
		t.Fatalf("progress: %v", err)
	}
	if err := db.UpdateTarget(ctx, job.ID, "@a", "completed", "", 2); err != nil {
		t.Fatalf("target: %v", err)
	}
	if err := db.MarkJobFinished(ctx, job.ID, store.JobCompleted, ""); err != nil {
		t.Fatalf("finish: %v", err)
	}

	got, err := db.GetJob(ctx, job.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Status != store.JobCompleted || got.Done != 1 || got.Options.DelaySecs != 3 {
		t.Fatalf("job after finish: %+v", got)
	}
	if got.StartedAt == 0 || got.FinishedAt == 0 {
		t.Fatal("timestamps not recorded")
	}
	if len(got.Targets) != 2 || got.Targets[0].Forwarded != 2 {
		t.Fatalf("targets: %+v", got.Targets)
	}

	if _, err := db.NextPendingJob(ctx); err != store.ErrNotFound {
		t.Fatalf("expected no pending jobs, got %v", err)
	}
}

func TestRecoverStaleJobs(t *testing.T) {
	db := newDB(t)
	ctx := context.Background()

	job, err := db.CreateJob(ctx, store.Job{Source: "@s", Mode: "last", FetchLast: 1, Targets: []store.JobTarget{{Target: "@a"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.MarkJobRunning(ctx, job.ID, "w1"); err != nil {
		t.Fatal(err)
	}
	n, err := db.RecoverStaleJobs(ctx)
	if err != nil || n != 1 {
		t.Fatalf("recover = %d, %v", n, err)
	}
	got, _ := db.GetJob(ctx, job.ID)
	if got.Status != store.JobPending || got.WorkerJobID != "" {
		t.Fatalf("after recover: %+v", got)
	}
}

func TestLogsAndStats(t *testing.T) {
	db := newDB(t)
	ctx := context.Background()

	db.Log(ctx, "info", "auth", "hello", map[string]any{"u": "admin"})
	logs, err := db.ListLogs(ctx, 10)
	if err != nil || len(logs) != 1 {
		t.Fatalf("logs = %v, %v", logs, err)
	}
	if logs[0].Meta["u"] != "admin" {
		t.Fatalf("meta = %v", logs[0].Meta)
	}

	stats, err := db.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Logs != 1 {
		t.Fatalf("stats.Logs = %d", stats.Logs)
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	db := newDB(t)
	ctx := context.Background()

	if _, ok, err := db.GetSetting(ctx, "missing"); err != nil || ok {
		t.Fatalf("missing setting = %v, %v", ok, err)
	}
	if err := db.SetSetting(ctx, "k", "v1"); err != nil {
		t.Fatal(err)
	}
	if err := db.SetSetting(ctx, "k", "v2"); err != nil {
		t.Fatal(err)
	}
	value, ok, err := db.GetSetting(ctx, "k")
	if err != nil || !ok || value != "v2" {
		t.Fatalf("setting = %q, %v, %v", value, ok, err)
	}
}

func TestPersistenceAcrossReopen(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := db.CreateChannel(ctx, store.Channel{Name: "A", Ref: "@a"}); err != nil {
		t.Fatal(err)
	}
	db.Close()

	again, err := store.Open(filepath.Clean(dir))
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer again.Close()
	channels, err := again.ListChannels(ctx)
	if err != nil || len(channels) != 1 {
		t.Fatalf("channels after reopen = %v, %v", channels, err)
	}
	_ = time.Now()
}
