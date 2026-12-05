package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// ErrNotFound is returned when a requested row does not exist.
var ErrNotFound = errors.New("not found")

const schema = `
PRAGMA journal_mode = WAL;
PRAGMA synchronous = NORMAL;
PRAGMA foreign_keys = ON;

CREATE TABLE IF NOT EXISTS accounts (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT NOT NULL,
    phone       TEXT NOT NULL,
    session_id  TEXT NOT NULL DEFAULT '',
    status      TEXT NOT NULL DEFAULT 'offline',
    username    TEXT NOT NULL DEFAULT '',
    tg_user_id  INTEGER NOT NULL DEFAULT 0,
    last_error  TEXT NOT NULL DEFAULT '',
    proxy       TEXT NOT NULL DEFAULT '',
    proxy_status TEXT NOT NULL DEFAULT 'unknown',
    proxy_checked_at INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS channels (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    name         TEXT NOT NULL,
    ref          TEXT NOT NULL UNIQUE,
    kind         TEXT NOT NULL DEFAULT 'group',
    note         TEXT NOT NULL DEFAULT '',
    status       TEXT NOT NULL DEFAULT 'unknown',
    member_count INTEGER NOT NULL DEFAULT 0,
    created_at   INTEGER NOT NULL,
    checked_at   INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS jobs (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    account_id    INTEGER NOT NULL DEFAULT 0,
    source        TEXT NOT NULL,
    mode          TEXT NOT NULL DEFAULT 'last',
    fetch_last    INTEGER NOT NULL DEFAULT 0,
    message_ids   TEXT NOT NULL DEFAULT '[]',
    options       TEXT NOT NULL DEFAULT '{}',
    status        TEXT NOT NULL DEFAULT 'pending',
    total         INTEGER NOT NULL DEFAULT 0,
    done          INTEGER NOT NULL DEFAULT 0,
    failed        INTEGER NOT NULL DEFAULT 0,
    worker_job_id TEXT NOT NULL DEFAULT '',
    error         TEXT NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    started_at    INTEGER NOT NULL DEFAULT 0,
    finished_at   INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS job_targets (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    job_id        INTEGER NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
    target        TEXT NOT NULL,
    status        TEXT NOT NULL DEFAULT 'pending',
    error         TEXT NOT NULL DEFAULT '',
    forwarded     INTEGER NOT NULL DEFAULT 0,
    updated_at    INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS logs (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    level      TEXT NOT NULL,
    kind       TEXT NOT NULL,
    message    TEXT NOT NULL,
    meta       TEXT NOT NULL DEFAULT '{}',
    created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_jobs_status ON jobs(status, id DESC);
CREATE INDEX IF NOT EXISTS idx_logs_created ON logs(id DESC);
CREATE INDEX IF NOT EXISTS idx_job_targets_job ON job_targets(job_id);
`

// DB is the SQLite-backed persistence layer.
type DB struct {
	sql *sql.DB
}

// Open creates or opens the database at dataDir/devyn.sqlite3.
func Open(dataDir string) (*DB, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(dataDir, "devyn.sqlite3")
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)", filepath.ToSlash(path))
	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// Single writer keeps SQLite contention low and memory flat.
	conn.SetMaxOpenConns(4)
	conn.SetMaxIdleConns(4)
	conn.SetConnMaxLifetime(time.Hour)
	if _, err := conn.Exec(schema); err != nil {
		conn.Close()
		return nil, err
	}
	db := &DB{sql: conn}
	if err := db.migrate(); err != nil {
		conn.Close()
		return nil, err
	}
	return db, nil
}

// migrate adds columns introduced after the first release. SQLite lacks
// "ADD COLUMN IF NOT EXISTS", so duplicate-column errors are ignored.
func (d *DB) migrate() error {
	columns := []struct{ name, ddl string }{
		{"proxy", `ALTER TABLE accounts ADD COLUMN proxy TEXT NOT NULL DEFAULT ''`},
		{"proxy_status", `ALTER TABLE accounts ADD COLUMN proxy_status TEXT NOT NULL DEFAULT 'unknown'`},
		{"proxy_checked_at", `ALTER TABLE accounts ADD COLUMN proxy_checked_at INTEGER NOT NULL DEFAULT 0`},
	}
	for _, col := range columns {
		if _, err := d.sql.Exec(col.ddl); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
			return fmt.Errorf("migrate %s: %w", col.name, err)
		}
	}
	return nil
}

// Close releases the database handle.
func (d *DB) Close() error { return d.sql.Close() }

// Ping verifies the database is reachable.
func (d *DB) Ping(ctx context.Context) error { return d.sql.PingContext(ctx) }

type Account struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	Phone          string `json:"phone"`
	SessionID      string `json:"-"`
	Status         string `json:"status"`
	Username       string `json:"username"`
	TGUserID       int64  `json:"tgUserId"`
	LastError      string `json:"lastError"`
	Proxy          string `json:"proxy"`
	ProxyStatus    string `json:"proxyStatus"`
	ProxyCheckedAt int64  `json:"proxyCheckedAt"`
	CreatedAt      int64  `json:"createdAt"`
	UpdatedAt      int64  `json:"updatedAt"`
}

func (d *DB) CreateAccount(ctx context.Context, a Account) (Account, error) {
	now := time.Now().Unix()
	if a.ProxyStatus == "" {
		a.ProxyStatus = "unknown"
	}
	res, err := d.sql.ExecContext(ctx,
		`INSERT INTO accounts(name, phone, session_id, status, username, tg_user_id, last_error, proxy, proxy_status, created_at, updated_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		a.Name, a.Phone, a.SessionID, a.Status, a.Username, a.TGUserID, a.LastError,
		a.Proxy, a.ProxyStatus, now, now)
	if err != nil {
		return Account{}, err
	}
	a.ID, err = res.LastInsertId()
	a.CreatedAt, a.UpdatedAt = now, now
	return a, err
}

func (d *DB) ListAccounts(ctx context.Context) ([]Account, error) {
	rows, err := d.sql.QueryContext(ctx,
		`SELECT id, name, phone, session_id, status, username, tg_user_id, last_error,
		        proxy, proxy_status, proxy_checked_at, created_at, updated_at
		 FROM accounts ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Account, 0, 8)
	for rows.Next() {
		var a Account
		if err := rows.Scan(&a.ID, &a.Name, &a.Phone, &a.SessionID, &a.Status, &a.Username,
			&a.TGUserID, &a.LastError, &a.Proxy, &a.ProxyStatus, &a.ProxyCheckedAt,
			&a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetAccount returns a single account by id.
func (d *DB) GetAccount(ctx context.Context, id int64) (Account, error) {
	var a Account
	err := d.sql.QueryRowContext(ctx,
		`SELECT id, name, phone, session_id, status, username, tg_user_id, last_error,
		        proxy, proxy_status, proxy_checked_at, created_at, updated_at
		 FROM accounts WHERE id = ?`, id).
		Scan(&a.ID, &a.Name, &a.Phone, &a.SessionID, &a.Status, &a.Username,
			&a.TGUserID, &a.LastError, &a.Proxy, &a.ProxyStatus, &a.ProxyCheckedAt,
			&a.CreatedAt, &a.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	return a, err
}

// SetAccountProxy stores the proxy address and the outcome of the latest check.
func (d *DB) SetAccountProxy(ctx context.Context, id int64, proxy, status string, checkedAt int64) error {
	res, err := d.sql.ExecContext(ctx,
		`UPDATE accounts SET proxy = ?, proxy_status = ?, proxy_checked_at = ?, updated_at = ? WHERE id = ?`,
		proxy, status, checkedAt, time.Now().Unix(), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) UpdateAccountAuth(ctx context.Context, id int64, sessionID, status, username string, tgUserID int64, lastErr string) error {
	res, err := d.sql.ExecContext(ctx,
		`UPDATE accounts SET session_id = ?, status = ?, username = ?, tg_user_id = ?, last_error = ?, updated_at = ? WHERE id = ?`,
		sessionID, status, username, tgUserID, lastErr, time.Now().Unix(), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) DeleteAccount(ctx context.Context, id int64) error {
	res, err := d.sql.ExecContext(ctx, `DELETE FROM accounts WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

type Channel struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Ref         string `json:"ref"`
	Kind        string `json:"kind"`
	Note        string `json:"note"`
	Status      string `json:"status"`
	MemberCount int64  `json:"memberCount"`
	CreatedAt   int64  `json:"createdAt"`
	CheckedAt   int64  `json:"checkedAt"`
}

func (d *DB) CreateChannel(ctx context.Context, c Channel) (Channel, error) {
	now := time.Now().Unix()
	checkedAt := int64(0)
	if c.Status != "" && c.Status != "unknown" {
		checkedAt = now
	}
	res, err := d.sql.ExecContext(ctx,
		`INSERT INTO channels(name, ref, kind, note, status, member_count, created_at, checked_at) VALUES(?,?,?,?,?,?,?,?)`,
		c.Name, c.Ref, c.Kind, c.Note, c.Status, c.MemberCount, now, checkedAt)
	if err != nil {
		return Channel{}, err
	}
	c.ID, err = res.LastInsertId()
	c.CreatedAt = now
	c.CheckedAt = checkedAt
	return c, err
}

func (d *DB) ListChannels(ctx context.Context) ([]Channel, error) {
	rows, err := d.sql.QueryContext(ctx,
		`SELECT id, name, ref, kind, note, status, member_count, created_at, checked_at
		 FROM channels ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Channel, 0, 16)
	for rows.Next() {
		var c Channel
		if err := rows.Scan(&c.ID, &c.Name, &c.Ref, &c.Kind, &c.Note, &c.Status,
			&c.MemberCount, &c.CreatedAt, &c.CheckedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (d *DB) UpdateChannelCheck(ctx context.Context, id int64, name, kind, status string, members int64) error {
	res, err := d.sql.ExecContext(ctx,
		`UPDATE channels SET name = ?, kind = ?, status = ?, member_count = ?, checked_at = ? WHERE id = ?`,
		name, kind, status, members, time.Now().Unix(), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) DeleteChannel(ctx context.Context, id int64) error {
	res, err := d.sql.ExecContext(ctx, `DELETE FROM channels WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

type JobOptions struct {
	JoinTargets bool `json:"joinTargets"`
	DropAuthor  bool `json:"dropAuthor"`
	Silent      bool `json:"silent"`
	StopOnError bool `json:"stopOnError"`
	DelaySecs   int  `json:"delaySeconds"`
}

type Job struct {
	ID          int64       `json:"id"`
	AccountID   int64       `json:"accountId"`
	Source      string      `json:"source"`
	Mode        string      `json:"mode"`
	FetchLast   int         `json:"fetchLast"`
	MessageIDs  []int       `json:"messageIds"`
	Options     JobOptions  `json:"options"`
	Status      string      `json:"status"`
	Total       int         `json:"total"`
	Done        int         `json:"done"`
	Failed      int         `json:"failed"`
	WorkerJobID string      `json:"-"`
	Error       string      `json:"error"`
	CreatedAt   int64       `json:"createdAt"`
	StartedAt   int64       `json:"startedAt"`
	FinishedAt  int64       `json:"finishedAt"`
	Targets     []JobTarget `json:"targets,omitempty"`
}

type JobTarget struct {
	ID        int64  `json:"id"`
	JobID     int64  `json:"jobId"`
	Target    string `json:"target"`
	Status    string `json:"status"`
	Error     string `json:"error"`
	Forwarded int    `json:"forwarded"`
	UpdatedAt int64  `json:"updatedAt"`
}

// Job status values.
const (
	JobPending   = "pending"
	JobRunning   = "running"
	JobCompleted = "completed"
	JobFailed    = "failed"
	JobCanceled  = "canceled"
)

func (d *DB) CreateJob(ctx context.Context, j Job) (Job, error) {
	ids, _ := json.Marshal(j.MessageIDs)
	opts, _ := json.Marshal(j.Options)
	now := time.Now().Unix()
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return Job{}, err
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx,
		`INSERT INTO jobs(account_id, source, mode, fetch_last, message_ids, options, status, total, created_at)
		 VALUES(?,?,?,?,?,?,?,?,?)`,
		j.AccountID, j.Source, j.Mode, j.FetchLast, string(ids), string(opts), JobPending, len(j.Targets), now)
	if err != nil {
		return Job{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Job{}, err
	}
	for _, t := range j.Targets {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO job_targets(job_id, target, status, updated_at) VALUES(?,?,?,?)`,
			id, t.Target, "pending", now); err != nil {
			return Job{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Job{}, err
	}
	j.ID, j.Status, j.Total, j.CreatedAt = id, JobPending, len(j.Targets), now
	return j, nil
}

func (d *DB) GetJob(ctx context.Context, id int64) (Job, error) {
	var j Job
	var ids, opts string
	err := d.sql.QueryRowContext(ctx,
		`SELECT id, account_id, source, mode, fetch_last, message_ids, options, status, total, done, failed,
		        worker_job_id, error, created_at, started_at, finished_at
		 FROM jobs WHERE id = ?`, id).
		Scan(&j.ID, &j.AccountID, &j.Source, &j.Mode, &j.FetchLast, &ids, &opts, &j.Status,
			&j.Total, &j.Done, &j.Failed, &j.WorkerJobID, &j.Error, &j.CreatedAt, &j.StartedAt, &j.FinishedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, err
	}
	_ = json.Unmarshal([]byte(ids), &j.MessageIDs)
	_ = json.Unmarshal([]byte(opts), &j.Options)
	targets, err := d.jobTargets(ctx, j.ID)
	if err != nil {
		return Job{}, err
	}
	j.Targets = targets
	return j, nil
}

func (d *DB) jobTargets(ctx context.Context, jobID int64) ([]JobTarget, error) {
	rows, err := d.sql.QueryContext(ctx,
		`SELECT id, job_id, target, status, error, forwarded, updated_at FROM job_targets WHERE job_id = ? ORDER BY id`, jobID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]JobTarget, 0, 8)
	for rows.Next() {
		var t JobTarget
		if err := rows.Scan(&t.ID, &t.JobID, &t.Target, &t.Status, &t.Error, &t.Forwarded, &t.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (d *DB) ListJobs(ctx context.Context, limit int) ([]Job, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := d.sql.QueryContext(ctx,
		`SELECT id, account_id, source, mode, fetch_last, message_ids, options, status, total, done, failed,
		        worker_job_id, error, created_at, started_at, finished_at
		 FROM jobs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Job, 0, limit)
	for rows.Next() {
		var j Job
		var ids, opts string
		if err := rows.Scan(&j.ID, &j.AccountID, &j.Source, &j.Mode, &j.FetchLast, &ids, &opts, &j.Status,
			&j.Total, &j.Done, &j.Failed, &j.WorkerJobID, &j.Error, &j.CreatedAt, &j.StartedAt, &j.FinishedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(ids), &j.MessageIDs)
		_ = json.Unmarshal([]byte(opts), &j.Options)
		out = append(out, j)
	}
	return out, rows.Err()
}

// NextPendingJob returns the oldest pending job, or ErrNotFound.
func (d *DB) NextPendingJob(ctx context.Context) (Job, error) {
	var id int64
	err := d.sql.QueryRowContext(ctx,
		`SELECT id FROM jobs WHERE status = ? ORDER BY id LIMIT 1`, JobPending).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, err
	}
	return d.GetJob(ctx, id)
}

func (d *DB) MarkJobRunning(ctx context.Context, id int64, workerJobID string) error {
	_, err := d.sql.ExecContext(ctx,
		`UPDATE jobs SET status = ?, worker_job_id = ?, started_at = ? WHERE id = ?`,
		JobRunning, workerJobID, time.Now().Unix(), id)
	return err
}

func (d *DB) MarkJobFinished(ctx context.Context, id int64, status, errMsg string) error {
	_, err := d.sql.ExecContext(ctx,
		`UPDATE jobs SET status = ?, error = ?, finished_at = ? WHERE id = ?`,
		status, errMsg, time.Now().Unix(), id)
	return err
}

func (d *DB) SetJobProgress(ctx context.Context, id int64, done, failed int) error {
	_, err := d.sql.ExecContext(ctx, `UPDATE jobs SET done = ?, failed = ? WHERE id = ?`, done, failed, id)
	return err
}

func (d *DB) SetJobStatus(ctx context.Context, id int64, status string) error {
	_, err := d.sql.ExecContext(ctx, `UPDATE jobs SET status = ? WHERE id = ?`, status, id)
	return err
}

func (d *DB) UpdateTarget(ctx context.Context, jobID int64, target, status, errMsg string, forwarded int) error {
	_, err := d.sql.ExecContext(ctx,
		`UPDATE job_targets SET status = ?, error = ?, forwarded = ?, updated_at = ? WHERE job_id = ? AND target = ?`,
		status, errMsg, forwarded, time.Now().Unix(), jobID, target)
	return err
}

type LogEntry struct {
	ID        int64          `json:"id"`
	Level     string         `json:"level"`
	Kind      string         `json:"kind"`
	Message   string         `json:"message"`
	Meta      map[string]any `json:"meta"`
	CreatedAt int64          `json:"createdAt"`
}

func (d *DB) Log(ctx context.Context, level, kind, message string, meta map[string]any) {
	if meta == nil {
		meta = map[string]any{}
	}
	raw, _ := json.Marshal(meta)
	_, _ = d.sql.ExecContext(ctx,
		`INSERT INTO logs(level, kind, message, meta, created_at) VALUES(?,?,?,?,?)`,
		level, kind, message, string(raw), time.Now().Unix())
}

func (d *DB) ListLogs(ctx context.Context, limit int) ([]LogEntry, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := d.sql.QueryContext(ctx,
		`SELECT id, level, kind, message, meta, created_at FROM logs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]LogEntry, 0, limit)
	for rows.Next() {
		var e LogEntry
		var meta string
		if err := rows.Scan(&e.ID, &e.Level, &e.Kind, &e.Message, &meta, &e.CreatedAt); err != nil {
			return nil, err
		}
		e.Meta = map[string]any{}
		_ = json.Unmarshal([]byte(meta), &e.Meta)
		out = append(out, e)
	}
	return out, rows.Err()
}

type Stats struct {
	Accounts int64 `json:"accounts"`
	Channels int64 `json:"channels"`
	Jobs     int64 `json:"jobs"`
	Running  int64 `json:"running"`
	Pending  int64 `json:"pending"`
	Done     int64 `json:"completed"`
	Logs     int64 `json:"logs"`
}

func (d *DB) Stats(ctx context.Context) (Stats, error) {
	var s Stats
	queries := []struct {
		dst *int64
		sql string
	}{
		{&s.Accounts, `SELECT COUNT(*) FROM accounts`},
		{&s.Channels, `SELECT COUNT(*) FROM channels`},
		{&s.Jobs, `SELECT COUNT(*) FROM jobs`},
		{&s.Running, `SELECT COUNT(*) FROM jobs WHERE status = 'running'`},
		{&s.Pending, `SELECT COUNT(*) FROM jobs WHERE status = 'pending'`},
		{&s.Done, `SELECT COUNT(*) FROM jobs WHERE status = 'completed'`},
		{&s.Logs, `SELECT COUNT(*) FROM logs`},
	}
	for _, q := range queries {
		if err := d.sql.QueryRowContext(ctx, q.sql).Scan(q.dst); err != nil {
			return Stats{}, err
		}
	}
	return s, nil
}

func (d *DB) GetSetting(ctx context.Context, key string) (string, bool, error) {
	var v string
	err := d.sql.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

func (d *DB) SetSetting(ctx context.Context, key, value string) error {
	_, err := d.sql.ExecContext(ctx,
		`INSERT INTO settings(key, value, updated_at) VALUES(?,?,?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, time.Now().Unix())
	return err
}

// RecoverStaleJobs marks jobs left running by a crash back to pending.
func (d *DB) RecoverStaleJobs(ctx context.Context) (int64, error) {
	res, err := d.sql.ExecContext(ctx,
		`UPDATE jobs SET status = ?, worker_job_id = '' WHERE status = ?`, JobPending, JobRunning)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
