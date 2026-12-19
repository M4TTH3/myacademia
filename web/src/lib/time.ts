// Times as the prototype words them: "20 minutes ago", "Yesterday", "Oct 28".

const month = new Intl.DateTimeFormat(undefined, { month: "short", day: "numeric" });
const monthYear = new Intl.DateTimeFormat(undefined, { month: "short", day: "numeric", year: "numeric" });
const full = new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" });

export function relative(iso: string | Date, now = new Date()): string {
  const t = typeof iso === "string" ? new Date(iso) : iso;
  const s = Math.round((now.getTime() - t.getTime()) / 1000);
  if (s < 45) return "Just now";
  const m = Math.round(s / 60);
  if (m < 60) return m === 1 ? "A minute ago" : `${m} minutes ago`;
  const startOfDay = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  if (t.getTime() >= startOfDay) {
    const h = Math.round(m / 60);
    return h <= 1 ? "An hour ago" : `${h} hours ago`;
  }
  if (t.getTime() >= startOfDay - 864e5) return "Yesterday";
  return t.getFullYear() === now.getFullYear() ? month.format(t) : monthYear.format(t);
}

export function fullTime(iso: string): string {
  return full.format(new Date(iso));
}

/** A YYYY-MM-DD date as "Nov 4", read in local time. */
export function shortDate(ymd: string): string {
  const [y, mo, d] = ymd.split("-").map(Number);
  const t = new Date(y, mo - 1, d);
  return t.getFullYear() === new Date().getFullYear() ? month.format(t) : monthYear.format(t);
}

export function seconds(n: number): string {
  if (n < 60) return n === 1 ? "1 second" : `${n} seconds`;
  const m = Math.ceil(n / 60);
  return m === 1 ? "1 minute" : `${m} minutes`;
}
