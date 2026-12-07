export function initials(name) {
  return name
    .trim()
    .split(" ")
    .filter(Boolean)
    .slice(0, 2)
    .map((word) => word[0].toUpperCase())
    .join("");
}

export function words(code) {
  return (code ?? "").split("_").join(" ");
}

export function formatDateTime(iso, timeZone) {
  return new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short", timeZone }).format(new Date(iso));
}

export function formatDate(iso, timeZone) {
  return new Intl.DateTimeFormat(undefined, { dateStyle: "long", timeZone }).format(new Date(iso));
}

const browsers = [["Edg", "Edge"], ["Firefox", "Firefox"], ["Chrome", "Chrome"], ["Safari", "Safari"]];
const systems = [["Windows", "Windows"], ["Android", "Android"], ["iPhone", "iPhone"], ["Mac OS", "macOS"], ["Linux", "Linux"]];

export function describeDevice(userAgent) {
  const browser = browsers.find(([marker]) => userAgent.includes(marker))?.[1] ?? "A browser";
  const system = systems.find(([marker]) => userAgent.includes(marker))?.[1];
  return system ? `${browser} on ${system}` : browser;
}

export function describeMovement(transfer, myTag) {
  if (transfer.kind === "top_up") return { route: "Top-up", amount: `+${transfer.to_amount} ${transfer.to_currency}` };
  if (transfer.kind === "withdrawal") return { route: "Withdrawal", amount: `−${transfer.amount} ${transfer.currency}` };
  if (transfer.from_tag === myTag) return { route: `To @${transfer.to_tag}`, amount: `−${transfer.amount} ${transfer.currency}` };
  return { route: `From @${transfer.from_tag}`, amount: `+${transfer.to_amount} ${transfer.to_currency}` };
}

// Sends carry the ID of their fraud decision; top-ups and withdrawals skip the check and have none.
function decisionNote(transfer) {
  return transfer.decision_id ? ` Decision #${transfer.decision_id}.` : "";
}

export function describeResult(transfer) {
  const converted = transfer.currency !== transfer.to_currency ? `, received as ${transfer.to_amount} ${transfer.to_currency}` : "";
  const note = decisionNote(transfer);
  if (transfer.status === "posted") return { tone: "done", text: `Done: ${transfer.amount} ${transfer.currency}${converted}.${note}` };
  if (transfer.status === "held") return { tone: "done", text: `Held for review: ${transfer.amount} ${transfer.currency} is set aside.${note}` };
  return { tone: "error", text: `Declined: ${words(transfer.reason)}. Nothing moved.${note}` };
}

export function formatUnits(units, decimals) {
  const digits = String(Math.abs(units)).padStart(decimals + 1, "0");
  const whole = digits.slice(0, digits.length - decimals);
  const fraction = digits.slice(digits.length - decimals);
  return `${units < 0 ? "-" : ""}${decimals ? `${whole}.${fraction}` : whole}`;
}

export function describeInput(name, value, base) {
  if (name.startsWith("transfer_count")) return `${words(name)}: ${value}`;
  return `${words(name)}: ${formatUnits(value, base.decimals)} ${base.code}`;
}

export function describeCondition(condition) {
  const subject = condition.metric === "amount" ? "amount" : `${words(condition.metric)} in ${condition.window_seconds} s`;
  return `${subject} ${condition.op} ${condition.value}`;
}

// The Grafana dashboard that the Go program passes admins on to (see deploy/grafana/dashboards/wallet.json): the panels the Health page embeds.
export const grafanaPanels = [
  { id: 1, title: "Requests per second" },
  { id: 2, title: "Request time" },
  { id: 3, title: "Transfers by status" },
  { id: 4, title: "Fraud check time against the limit" },
  { id: 5, title: "Fallback rate" },
  { id: 7, title: "Outbox backlog" },
  { id: 8, title: "Oldest event in the outbox" },
  { id: 11, title: "Database connections" },
];

export const grafanaDashboardUrl = "/grafana/d/wallet/wallet";

export function grafanaPanelUrl(panelId) {
  return `/grafana/d-solo/wallet/wallet?orgId=1&panelId=${panelId}&refresh=10s&from=now-15m&to=now&theme=light`;
}

// The worst status among the parts, for the line at the top of the page.
export function overallLine(report) {
  const parts = report?.components ?? [];
  const count = (status) => parts.filter((part) => part.status === status).length;
  if (count("fail") > 0) return `${count("fail")} of ${parts.length} parts are failing`;
  if (count("warn") > 0) return `${count("warn")} of ${parts.length} parts need a look`;
  return "Everything is working";
}
