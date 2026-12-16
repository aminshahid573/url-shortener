import type { DailyCount } from "../api/types";
import { formatDay, formatNumber } from "../lib/format";

const width = 600;
const height = 120;

/** Bars of clicks per day, with unique visitors drawn inside them when known. */
export function DailyChart({ days }: { days: DailyCount[] }) {
  const first = days[0];
  const last = days.at(-1);
  if (!first || !last) return null;

  const max = Math.max(1, ...days.map((d) => d.clicks));
  const slot = width / days.length;
  const barWidth = Math.max(slot - 2, 1);
  const total = days.reduce((sum, d) => sum + d.clicks, 0);
  const hasVisitors = days.some((d) => d.visitors !== undefined);

  return (
    <figure className="chart">
      <svg
        viewBox={`0 0 ${width} ${height}`}
        preserveAspectRatio="none"
        role="img"
        aria-label={`${formatNumber(total)} clicks over ${days.length} days`}
      >
        <line
          className="baseline"
          x1={0}
          y1={height - 0.5}
          x2={width}
          y2={height - 0.5}
        />
        {days.map((d, i) => {
          const x = i * slot + 1;
          const h = (d.clicks / max) * height;
          const vh = ((d.visitors ?? 0) / max) * height;
          const label = `${formatDay(d.date)}: ${formatNumber(d.clicks)} clicks${
            d.visitors === undefined
              ? ""
              : `, ${formatNumber(d.visitors)} visitors`
          }`;
          return (
            <g key={d.date}>
              <title>{label}</title>
              {/* A full-height hit area so the tooltip works on empty days too. */}
              <rect
                className="hit"
                x={x}
                y={0}
                width={barWidth}
                height={height}
              />
              <rect
                className="clicks"
                x={x}
                y={height - h}
                width={barWidth}
                height={h}
              />
              {vh > 0 && (
                <rect
                  className="visitors"
                  x={x}
                  y={height - vh}
                  width={barWidth}
                  height={vh}
                />
              )}
            </g>
          );
        })}
      </svg>
      <figcaption>
        <span>{formatDay(first.date)}</span>
        {hasVisitors && (
          <span className="legend">
            <i className="key clicks" /> clicks <i className="key visitors" />{" "}
            unique visitors
          </span>
        )}
        <span>{formatDay(last.date)}</span>
      </figcaption>
    </figure>
  );
}
