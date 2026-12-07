/**
 * E2E harness: starts the real Go backend against a fake Telegram worker and
 * a temp data dir, then serves the built frontend through the backend itself.
 */
import { spawn } from "node:child_process";
import { mkdtempSync, mkdirSync, writeFileSync, existsSync } from "node:fs";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

const ROOT = resolve(import.meta.dirname, "../..");
const PORT = Number(process.env.DEVYN_E2E_PORT || 8099);
const WORKER_PORT = PORT + 1;

const dataDir = mkdtempSync(join(tmpdir(), "devyn-e2e-"));
mkdirSync(dataDir, { recursive: true });

const WORKER_TOKEN = "e2e-worker-token";

// --- Fake Telegram worker ------------------------------------------------
const jobs = new Map();
const importJobs = new Map();
const workerServer = createServer((req, res) => {
  const send = (status, body) => {
    res.writeHead(status, { "Content-Type": "application/json" });
    res.end(JSON.stringify(body));
  };
  const chunks = [];
  req.on("data", (c) => chunks.push(c));
  req.on("end", () => {
    const raw = Buffer.concat(chunks).toString("utf8");
    let body = {};
    const isMultipart = String(req.headers["content-type"] || "").startsWith("multipart/");
    if (raw && !isMultipart) {
      try {
        body = JSON.parse(raw);
      } catch (err) {
        return send(400, { code: "bad_json", message: err.message });
      }
    }
    const url = new URL(req.url, "http://localhost");

    if (req.headers.authorization !== `Bearer ${WORKER_TOKEN}` && url.pathname !== "/health") {
      return send(401, { code: "unauthorized", message: "bad token" });
    }
    if (url.pathname === "/health") return send(200, { ok: true, configured: true });
    if (url.pathname === "/status")
      return send(200, {
        ok: true, configured: true, connected: true, authorized: true,
        activeSessions: 1, connectedSessions: 1,
        username: "devyn_e2e", userId: 7, lastError: "",
      });
    if (url.pathname === "/config" && req.method === "PUT")
      return send(200, {
        configured: true, apiId: body.apiId, apiHash: "abcd****************wxyz",
        source: "saved", fromEnv: false,
      });
    if (url.pathname === "/config")
      return send(200, {
        configured: true, apiId: 1234567, apiHash: "abcd****************wxyz",
        source: "saved", fromEnv: false,
      });
    if (url.pathname === "/sessions")
      return send(200, {
        sessions: [
          { sessionId: "acct-e2e", connected: true, authorized: true, username: "devyn_e2e", userId: 7, phone: "+84900000000" },
        ],
      });
    if (url.pathname === "/sessions/import")
      return send(200, { stage: "ready", sessionId: body.sessionId || "acct-e2e", username: "imported_user", userId: 9 });
    if (url.pathname === "/sessions/import-files" && req.method === "POST") {
      if (!String(body.directory || "").trim())
        return send(400, { code: "bad_request", message: "Đường dẫn thư mục trống" });
      const stamp = Date.now().toString(36);
      const jobId = `import-${stamp}`;
      importJobs.set(jobId, {
        jobId,
        status: "running",
        total: 2,
        done: 0,
        imported: 0,
        failed: 0,
        results: [],
        error: "",
        polls: 0,
      });
      return send(200, { jobId, status: "running", total: 2, done: 0 });
    }
    if (url.pathname === "/sessions/import-upload" && req.method === "POST") {
      const match = /filename="([^"]+)"/.exec(raw);
      const name = match ? match[1] : "upload.bin";
      const stamp = Date.now().toString(36);
      const jobId = `upload-${stamp}`;
      importJobs.set(jobId, {
        jobId,
        status: "running",
        total: 2,
        done: 0,
        imported: 0,
        failed: 0,
        results: [],
        error: "",
        polls: 0,
        fromUpload: true,
      });
      return send(200, { jobId, status: "running", total: 2, done: 0, fileName: name });
    }
    const importPoll = url.pathname.match(/^\/sessions\/import-files\/([^/]+)$/);
    if (importPoll && req.method === "GET") {
      const polledId = importPoll[1];
      const job = importJobs.get(polledId);
      if (!job) return send(404, { code: "not_found", message: "Không tìm thấy tiến trình nhập session" });
      job.polls += 1;
      if (job.polls >= 1) {
        job.status = "completed";
        job.done = 2;
        job.imported = 1;
        job.failed = 1;
        job.results = [
          { sessionId: `acct-dir-${polledId}`, source: `${polledId}/84900000001.session`,
            ok: true, authorized: true, username: "dir_user", userId: 10, phone: "84900000001",
            sessionString: `1${"A".repeat(350)}`, error: "" },
          { sessionId: `acct-dead-${polledId}`, source: `${polledId}/84900000002.session`,
            ok: false, authorized: false, username: "", userId: 0, phone: "84900000002",
            sessionString: `1${"B".repeat(350)}`, error: "Phiên không còn hiệu lực" },
        ];
      }
      return send(200, job);
    }
    if (url.pathname === "/auth/logout") return send(200, { ok: true });
    if (url.pathname === "/auth/send-code")
      return send(200, { stage: "code_sent", phone: body.phone, needCode: true, sessionId: "acct-e2e" });
    if (url.pathname === "/auth/sign-in")
      return send(200, { stage: "ready", sessionId: "acct-e2e", username: "devyn_e2e", userId: 7 });
    if (url.pathname === "/auth/password")
      return send(200, { stage: "ready", sessionId: "acct-e2e", username: "devyn_e2e", userId: 7 });
    if (url.pathname === "/forward" && req.method === "POST") {
      const id = body.jobId;
      const job = {
        status: "running", polls: 0,
        targets: (body.targets || []).map((t) => ({ target: t, status: "pending", forwarded: 0, error: "" })),
      };
      jobs.set(id, job);
      return send(200, serialize(id, job));
    }
    const poll = url.pathname.match(/^\/forward\/(.+)$/);
    if (poll && req.method === "GET") {
      const job = jobs.get(poll[1]);
      if (!job) return send(404, { code: "not_found", message: "no job" });
      job.polls += 1;
      if (job.polls >= 1) {
        job.status = "completed";
        for (const t of job.targets) {
          t.status = "completed";
          t.forwarded = 3;
        }
      }
      return send(200, serialize(poll[1], job));
    }
    if (poll && req.method === "DELETE") return send(200, { ok: true });
    return send(404, { code: "not_found", message: "unknown" });
  });
});

function serialize(id, job) {
  const done = job.targets.filter((t) => t.status === "completed").length;
  const failed = job.targets.filter((t) => t.status === "failed").length;
  return { jobId: id, status: job.status, done, failed, targets: job.targets };
}

await new Promise((ok) => workerServer.listen(WORKER_PORT, "127.0.0.1", ok));

// --- Environment for the Go backend -------------------------------------
const env = {
  ...process.env,
  DEVYN_ENV: "test",
  DEVYN_ADDR: `127.0.0.1:${PORT}`,
  DEVYN_DATA_DIR: join(dataDir, "data"),
  DEVYN_FRONTEND_DIR: join(ROOT, "frontend"),
  DEVYN_WORKER_URL: `http://127.0.0.1:${WORKER_PORT}`,
  DEVYN_WORKER_TOKEN: WORKER_TOKEN,
  DEVYN_ADMIN_USER: "e2e",
  DEVYN_ADMIN_PASSWORD: "e2e-password-123",
  DEVYN_SESSION_SECRET: "e2e-session-secret-value-0123456789",
  DEVYN_SESSION_TTL: "1h",
  DEVYN_DEFAULT_DELAY: "1",
  DEVYN_MAX_PER_MINUTE: "60",
};

const exe = join(ROOT, "devyn-backend.exe");
if (!existsSync(exe)) {
  console.error("devyn-backend.exe missing. Run install.bat first.");
  process.exit(1);
}

const backend = spawn(exe, [], { cwd: ROOT, env, stdio: ["ignore", "pipe", "pipe"] });
backend.stdout.on("data", (d) => process.stdout.write(`[backend] ${d}`));
backend.stderr.on("data", (d) => process.stderr.write(`[backend] ${d}`));

const shutdown = () => {
  try { backend.kill(); } catch {}
  try { workerServer.close(); } catch {}
  process.exit(0);
};
process.on("SIGINT", shutdown);
process.on("SIGTERM", shutdown);
process.on("exit", shutdown);

// Keep the process alive; Playwright kills it after the run.
setInterval(() => {}, 1 << 30);
