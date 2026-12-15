// Spike test: a link goes viral. Redirect traffic jumps from a trickle to
// several thousand requests per second for one code, which exercises the
// cache, request coalescing and the click pipeline under sudden load.
//
//   k6 run loadtest/spike.js
import http from "k6/http";
import { check, fail } from "k6";

const BASE_URL = __ENV.BASE_URL || "http://localhost:8080";
const API_KEY = __ENV.API_KEY || "";
const PEAK = Number(__ENV.PEAK_RPS || 5000);

export const options = {
  discardResponseBodies: true,
  scenarios: {
    viral: {
      executor: "ramping-arrival-rate",
      startRate: 10,
      timeUnit: "1s",
      preAllocatedVUs: 200,
      maxVUs: 2000,
      stages: [
        { target: 10, duration: "30s" },
        { target: PEAK, duration: "10s" },
        { target: PEAK, duration: "1m" },
        { target: 10, duration: "30s" },
      ],
    },
  },
  thresholds: {
    http_req_failed: ["rate<0.01"],
    http_req_duration: ["p(99)<100"],
  },
};

export function setup() {
  const headers = { "Content-Type": "application/json" };
  if (API_KEY) {
    headers.Authorization = `Bearer ${API_KEY}`;
  }
  const res = http.post(`${BASE_URL}/api/v1/links`, JSON.stringify({ url: "https://example.com/viral" }), {
    headers,
    responseType: "text",
  });
  if (res.status !== 201) {
    fail(`setup: create returned ${res.status}: ${res.body}`);
  }
  return { code: res.json("code") };
}

export default function (data) {
  const res = http.get(`${BASE_URL}/${data.code}`, { redirects: 0, tags: { name: "GET /{code}" } });
  check(res, { "redirect is 302": (r) => r.status === 302 });
}
