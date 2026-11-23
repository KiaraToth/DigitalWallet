export class ApiError extends Error {
  constructor(status, code, message) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

let onSignedOut = () => {};

export function whenSignedOut(handler) {
  onSignedOut = handler;
}

export async function api(method, path, body, { idempotencyKey } = {}) {
  const headers = { "X-Requested-With": "fetch" };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  if (idempotencyKey) headers["Idempotency-Key"] = idempotencyKey;

  const response = await fetch(`/v1${path}`, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (response.status === 204) return null;

  const data = await response.json().catch(() => null);
  if (response.ok) return data;

  const error = new ApiError(
    response.status,
    data?.error?.code ?? "unknown",
    data?.error?.message ?? `The server answered ${response.status}.`,
  );
  if (error.code === "not_signed_in") onSignedOut();
  throw error;
}
