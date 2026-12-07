/** Typed fetch wrapper for the Go backend API. */

export class ApiError extends Error {
  constructor(message, { code = "error", status = 0, retryAfter = 0 } = {}) {
    super(message);
    this.name = "ApiError";
    this.code = code;
    this.status = status;
    this.retryAfter = retryAfter;
  }
}

async function request(method, path, body) {
  const options = {
    method,
    credentials: "same-origin",
    headers: { Accept: "application/json" },
  };
  if (body !== undefined) {
    options.headers["Content-Type"] = "application/json";
    options.body = JSON.stringify(body);
  }

  let response;
  try {
    response = await fetch(path, options);
  } catch (error) {
    throw new ApiError("Không kết nối được backend", { code: "network_error" });
  }

  if (response.status === 204) return null;

  let payload = null;
  const text = await response.text();
  if (text) {
    try {
      payload = JSON.parse(text);
    } catch {
      payload = { error: { message: text } };
    }
  }

  if (!response.ok) {
    const detail = payload?.error || payload?.detail || {};
    const message =
      (typeof detail === "string" ? detail : detail.message) ||
      payload?.message ||
      `Yêu cầu thất bại (${response.status})`;
    throw new ApiError(message, {
      code: detail.code || "http_error",
      status: response.status,
      retryAfter: detail.retryAfter || 0,
    });
  }
  return payload;
}

async function requestUpload(path, file) {
  const form = new FormData();
  form.append("file", file, file.name);
  let response;
  try {
    response = await fetch(path, { method: "POST", credentials: "same-origin", body: form });
  } catch {
    throw new ApiError("Không kết nối được backend", { code: "network_error" });
  }
  const text = await response.text();
  let payload = null;
  if (text) {
    try {
      payload = JSON.parse(text);
    } catch {
      payload = { error: { message: text } };
    }
  }
  if (!response.ok) {
    const detail = payload?.error || {};
    throw new ApiError(
      (typeof detail === "string" ? detail : detail.message) || `Tải tệp thất bại (${response.status})`,
      { code: detail.code || "http_error", status: response.status, retryAfter: detail.retryAfter || 0 },
    );
  }
  return payload;
}

export const api = {
  session: () => request("GET", "/api/auth/session"),
  login: (username, password) => request("POST", "/api/auth/login", { username, password }),
  logout: () => request("POST", "/api/auth/logout", {}),
  overview: () => request("GET", "/api/overview"),

  accounts: () => request("GET", "/api/accounts"),
  deleteAccount: (id) => request("DELETE", `/api/accounts/${id}`),
  loginStart: (name, phone) => request("POST", "/api/accounts/login/start", { name, phone }),
  loginCode: (accountId, sessionId, code) =>
    request("POST", "/api/accounts/login/code", { accountId, sessionId, code }),
  loginPassword: (accountId, sessionId, password) =>
    request("POST", "/api/accounts/login/password", { accountId, sessionId, password }),
  importSessions: (payload) => request("POST", "/api/accounts/session/import", payload),
  importSessionDir: (payload) => request("POST", "/api/accounts/session/import-dir", payload),
  importSessionUpload: (file) => requestUpload("/api/accounts/session/import-upload", file),
  importSessionDirStatus: (jobId) =>
    request("GET", `/api/accounts/session/import-dir/${encodeURIComponent(jobId)}`),
  checkProxy: (payload) => request("POST", "/api/accounts/proxy/check", payload),
  workerConfig: () => request("GET", "/api/worker/config"),
  saveCredentials: (apiId, apiHash) => request("POST", "/api/worker/credentials", { apiId, apiHash }),
  parseProxies: (text) => request("POST", "/api/proxies/parse", { text }),
  checkProxies: (proxies, concurrency = 12) =>
    request("POST", "/api/proxies/check", { proxies, concurrency }),

  jobs: (limit = 50) => request("GET", `/api/jobs?limit=${limit}`),
  job: (id) => request("GET", `/api/jobs/${id}`),
  createJob: (payload) => request("POST", "/api/jobs", payload),
  cancelJob: (id) => request("POST", `/api/jobs/${id}/cancel`, {}),

  logs: (limit = 100) => request("GET", `/api/logs?limit=${limit}`),
  settings: () => request("GET", "/api/settings"),
  updateSettings: (payload) => request("PUT", "/api/settings", payload),
  workerStatus: () => request("GET", "/api/worker/status"),
};
