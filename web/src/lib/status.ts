import type { Link } from "../api/types";

export type LinkStatus = "active" | "expired" | "disabled";

export function linkStatus(link: Link, now = Date.now()): LinkStatus {
  if (link.disabled_at) return "disabled";
  if (link.expires_at && new Date(link.expires_at).getTime() <= now)
    return "expired";
  return "active";
}
