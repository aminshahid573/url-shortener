// Shapes of the JSON the API sends and accepts. api/openapi.yaml in the
// repository root is the source of truth.

export interface Variant {
  name: string;
  url: string;
  weight: number;
}

export interface Link {
  code: string;
  short_url: string;
  url: string;
  variants?: Variant[];
  created_at: string;
  expires_at?: string;
  disabled_at?: string;
}

export interface LinkPage {
  links: Link[];
  next_cursor?: string;
}

export interface VariantInput {
  name?: string;
  url: string;
  weight?: number;
}

export interface CreateLinkInput {
  url?: string;
  variants?: VariantInput[];
  alias?: string;
  expires_at?: string;
}

/** Omitted fields are left unchanged; null clears variants or the expiry. */
export interface UpdateLinkInput {
  url?: string;
  variants?: VariantInput[] | null;
  expires_at?: string | null;
}

export interface ErrorDetail {
  code: string;
  message: string;
  field?: string;
}

export interface BatchItem {
  index: number;
  status: number;
  link?: Link;
  error?: ErrorDetail;
}

export interface BatchResult {
  created: number;
  failed: number;
  results: BatchItem[];
}

export interface DailyCount {
  date: string;
  clicks: number;
  /** Absent when the server does not count unique visitors. */
  visitors?: number;
}

export interface Stats {
  code: string;
  total_clicks: number;
  last_clicked_at?: string;
  daily: DailyCount[];
  top_referrers: { referrer: string; clicks: number }[];
  devices: { device: string; clicks: number }[];
  variants?: (Variant & { clicks: number })[];
}

export interface Readiness {
  status: "ok" | "degraded";
  checks: Record<string, string>;
}

export interface RateLimit {
  limit: number;
  remaining: number;
  /** Seconds until the quota is full again. */
  reset: number;
}
