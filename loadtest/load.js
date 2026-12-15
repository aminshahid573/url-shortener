// Load test for url-shortener.
//
//   k6 run loadtest/load.js
//   BASE_URL=https://sho.rt API_KEY=usk_... k6 run loadtest/load.js
//
// Run it against a deployment with RATE_LIMIT_REQUESTS raised (or the limit
// disabled), otherwise the create scenario mostly measures 429s.
import http from "k6/http";
import { check, fail } from "k6";
import { Counter, Trend } from "k6/metrics";

const BASE_URL = __ENV.BASE_URL || "http://localhost:8080";
const API_KEY = __ENV.API_KEY || "";
const LINKS = Number(__ENV.LINKS || 500);
const DURATION = __ENV.DURATION || "2m";

const headers = { "Content-Type": "application/json" };
if (API_KEY) {
  headers.Authorization = `Bearer ${API_KEY}`;
}

const redirectLatency = new Trend("redirect_latency", true);
const created = new Counter("links_created");

export const options = {
  discardResponseBodies: true,
  scenarios: {
    // Redirects dominate real traffic.
    redirects: {
      executor: "constant-arrival-rate",
      exec: "redirect",
      rate: Number(__ENV.REDIRECT_RPS || 1000),
      timeUnit: "1s",
      duration: DURATION,
      preAllocatedVUs: 100,
      maxVUs: 500,
    },
    creates: {
      executor: "constant-arrival-rate",
      exec: "create",
      rate: Number(__ENV.CREATE_RPS || 50),
      timeUnit: "1s",
      duration: DURATION,
      preAllocatedVUs: 20,
      maxVUs: 100,
    },
    stats: {
      executor: "constant-arrival-rate",
      exec: "stats",
      rate: Number(__ENV.STATS_RPS || 10),
      timeUnit: "1s",
      duration: DURATION,
      preAllocatedVUs: 5,
      maxVUs: 20,
    },
  },
  thresholds: {
    http_req_failed: ["rate<0.01"],
    "redirect_latency": ["p(95)<25", "p(99)<100"],
    "http_req_duration{scenario:creates}": ["p(95)<150"],
    "http_req_duration{scenario:stats}": ["p(95)<100"],
  },
};

// setup creates the links the redirect scenario will hit, in batches of 100.
export function setup() {
  const codes = [];
  const runId = Date.now().toString(36);

  for (let start = 0; start < LINKS; start += 100) {
    const items = [];
    for (let i = start; i < Math.min(start + 100, LINKS); i++) {
      items.push({ url: `https://example.com/load/${runId}/${i}` });
    }
    const res = http.post(`${BASE_URL}/api/v1/links/batch`, JSON.stringify({ links: items }), {
      headers,
      responseType: "text",
    });
    if (res.status !== 200) {
      fail(`setup: batch create returned ${res.status}: ${res.body}`);
    }
    for (const r of res.json("results")) {
      if (r.link) {
        codes.push(r.link.code);
      }
    }
  }
  if (codes.length === 0) {
    fail("setup: no links were created");
  }
  return { codes };
}

function pick(codes) {
  return codes[Math.floor(Math.random() * codes.length)];
}

export function redirect(data) {
  const res = http.get(`${BASE_URL}/${pick(data.codes)}`, {
    redirects: 0,
    tags: { name: "GET /{code}" },
  });
  redirectLatency.add(res.timings.duration);
  check(res, { "redirect is 302": (r) => r.status === 302 });
}

export function create() {
  const body = JSON.stringify({ url: `https://example.com/new/${__VU}/${__ITER}/${Math.random()}` });
  const res = http.post(`${BASE_URL}/api/v1/links`, body, {
    headers: { ...headers, "Idempotency-Key": `${__VU}-${__ITER}-${Date.now()}` },
    tags: { name: "POST /api/v1/links" },
  });
  if (check(res, { "create is 201": (r) => r.status === 201 })) {
    created.add(1);
  }
}

export function stats(data) {
  const res = http.get(`${BASE_URL}/api/v1/links/${pick(data.codes)}/stats?days=7`, {
    headers,
    tags: { name: "GET /api/v1/links/{code}/stats" },
  });
  check(res, { "stats is 200": (r) => r.status === 200 });
}
