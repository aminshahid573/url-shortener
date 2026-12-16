import type { Link } from "../api/types";
import { linkStatus } from "../lib/status";

export function StatusBadge({ link }: { link: Link }) {
  const status = linkStatus(link);
  if (status === "active") return null;
  return <span className={`badge ${status}`}>{status}</span>;
}
