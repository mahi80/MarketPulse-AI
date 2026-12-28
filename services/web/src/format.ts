// Display helpers. All timestamps are rendered in IST (Asia/Kolkata).
const TZ = "Asia/Kolkata";

export function fmtTs(ts: number): string {
  return new Date(ts * 1000).toLocaleString("en-IN", {
    timeZone: TZ,
    day: "2-digit",
    month: "short",
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  });
}

export function fmtDateTime(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString("en-IN", {
    timeZone: TZ,
    day: "2-digit",
    month: "short",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hourCycle: "h23",
  });
}

export function fmtNum(v: number, digits = 2): string {
  return v.toLocaleString("en-IN", {
    minimumFractionDigits: digits,
    maximumFractionDigits: digits,
  });
}

export function fmtSigned(v: number, digits = 2): string {
  return (v > 0 ? "+" : "") + fmtNum(v, digits);
}

export function fmtPct(v: number, digits = 2): string {
  return `${v.toFixed(digits)}%`;
}

export function fmtSignedPct(v: number, digits = 2): string {
  return (v > 0 ? "+" : "") + v.toFixed(digits) + "%";
}

export function inr(v: number): string {
  return `₹${fmtNum(v)}`;
}
