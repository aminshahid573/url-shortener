import { useState } from "react";
import { api } from "../api/client";
import { useResource } from "../hooks/useResource";
import { formatNumber, percent, timeAgo } from "../lib/format";
import { DailyChart } from "./DailyChart";
import { ErrorMessage } from "./ErrorMessage";

const ranges = [7, 30, 90, 365];

export function LinkStats({ code }: { code: string }) {
  const [days, setDays] = useState(30);
  const stats = useResource(`stats:${code}:${days}`, (signal) =>
    api.getStats(code, days, signal),
  );
  const s = stats.data;

  const inRange = s?.daily.reduce((sum, d) => sum + d.clicks, 0) ?? 0;
  const today = s?.daily.at(-1);
  const variantClicks = s?.variants?.reduce((sum, v) => sum + v.clicks, 0) ?? 0;
  const variantWeight = s?.variants?.reduce((sum, v) => sum + v.weight, 0) ?? 0;

  return (
    <section>
      <div className="section-head">
        <h2>Clicks</h2>
        <select
          aria-label="Period"
          value={days}
          onChange={(e) => {
            setDays(Number(e.target.value));
          }}
        >
          {ranges.map((n) => (
            <option key={n} value={n}>
              Last {n} days
            </option>
          ))}
        </select>
        <button
          type="button"
          className="quiet"
          disabled={stats.loading}
          onClick={stats.reload}
        >
          Refresh
        </button>
      </div>

      {stats.error !== undefined && <ErrorMessage error={stats.error} />}
      {!s && stats.error === undefined && <p className="muted">Loading…</p>}
      {s && (
        <>
          <dl className="numbers">
            <div>
              <dt>All time</dt>
              <dd>{formatNumber(s.total_clicks)}</dd>
            </div>
            <div>
              <dt>Last {days} days</dt>
              <dd>{formatNumber(inRange)}</dd>
            </div>
            {today?.visitors !== undefined && (
              <div>
                <dt>Visitors today</dt>
                <dd>{formatNumber(today.visitors)}</dd>
              </div>
            )}
            <div>
              <dt>Last click</dt>
              <dd>
                {s.last_clicked_at ? timeAgo(s.last_clicked_at) : "never"}
              </dd>
            </div>
          </dl>

          <DailyChart days={s.daily} />

          {s.variants && s.variants.length > 0 && (
            <table className="variant-stats">
              <thead>
                <tr>
                  <th>Variant</th>
                  <th>URL</th>
                  <th className="num">Traffic</th>
                  <th className="num">Clicks</th>
                  <th className="num">Share</th>
                </tr>
              </thead>
              <tbody>
                {s.variants.map((v) => (
                  <tr key={v.name}>
                    <td className="mono">{v.name}</td>
                    <td className="truncate">{v.url}</td>
                    <td className="num">{percent(v.weight, variantWeight)}%</td>
                    <td className="num">{formatNumber(v.clicks)}</td>
                    <td className="num">{percent(v.clicks, variantClicks)}%</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}

          <div className="columns">
            <table>
              <thead>
                <tr>
                  <th>Referrer</th>
                  <th className="num">Clicks</th>
                </tr>
              </thead>
              <tbody>
                {s.top_referrers.map((r) => (
                  <tr key={r.referrer}>
                    <td className="truncate">{r.referrer}</td>
                    <td className="num">{formatNumber(r.clicks)}</td>
                  </tr>
                ))}
                {s.top_referrers.length === 0 && (
                  <tr>
                    <td colSpan={2} className="muted">
                      No clicks yet
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
            <table>
              <thead>
                <tr>
                  <th>Device</th>
                  <th className="num">Clicks</th>
                </tr>
              </thead>
              <tbody>
                {s.devices.map((d) => (
                  <tr key={d.device}>
                    <td>{d.device}</td>
                    <td className="num">
                      {formatNumber(d.clicks)}{" "}
                      <span className="muted">
                        ({percent(d.clicks, s.total_clicks)}%)
                      </span>
                    </td>
                  </tr>
                ))}
                {s.devices.length === 0 && (
                  <tr>
                    <td colSpan={2} className="muted">
                      No clicks yet
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
          <p className="hint">
            Bots and link previews are not counted. New clicks show up within a
            few seconds.
          </p>
        </>
      )}
    </section>
  );
}
