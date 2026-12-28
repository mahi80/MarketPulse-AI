import { useMemo } from "react";
import { fmtNum } from "../format";
import type { PayoffPoint } from "../types";

interface Props {
  points: PayoffPoint[];
  breakevens: number[];
  spot: number;
  height?: number;
}

const W = 800;

// Hand-rolled SVG expiry payoff chart — no charting dependency. Positive P&L is
// drawn in the up colour, negative in the down colour, with the zero line as
// the baseline, breakevens as dots and the current spot as a dashed marker.
export function PayoffChart({ points, breakevens, spot, height = 260 }: Props) {
  const H = height;

  const geom = useMemo(() => {
    if (points.length < 2) return null;
    const padL = 78;
    const padR = 14;
    const padT = 14;
    const padB = 30;
    let min = 0;
    let max = 0;
    for (const p of points) {
      if (p.pnl < min) min = p.pnl;
      if (p.pnl > max) max = p.pnl;
    }
    if (min === max) {
      min -= 1;
      max += 1;
    }
    const span = max - min;
    // Small padding so flat lines at the extrema stay inside the frame.
    const yLo = min - span * 0.06;
    const yHi = max + span * 0.06;
    const sMin = points[0].spot;
    const sMax = points[points.length - 1].spot;
    const innerW = W - padL - padR;
    const innerH = H - padT - padB;
    const x = (s: number) => padL + ((s - sMin) / (sMax - sMin)) * innerW;
    const y = (v: number) => padT + (1 - (v - yLo) / (yHi - yLo)) * innerH;

    type Seg = { x1: number; y1: number; x2: number; y2: number; up: boolean };
    const segs: Seg[] = [];
    for (let i = 0; i < points.length - 1; i++) {
      const a = points[i];
      const b = points[i + 1];
      if (a.pnl >= 0 && b.pnl >= 0) {
        segs.push({ x1: x(a.spot), y1: y(a.pnl), x2: x(b.spot), y2: y(b.pnl), up: true });
      } else if (a.pnl < 0 && b.pnl < 0) {
        segs.push({ x1: x(a.spot), y1: y(a.pnl), x2: x(b.spot), y2: y(b.pnl), up: false });
      } else {
        // Split the segment at the zero crossing.
        const t = a.pnl / (a.pnl - b.pnl);
        const crossSpot = a.spot + (b.spot - a.spot) * t;
        const cx = x(crossSpot);
        const cy = y(0);
        segs.push({ x1: x(a.spot), y1: y(a.pnl), x2: cx, y2: cy, up: a.pnl >= 0 });
        segs.push({ x1: cx, y1: cy, x2: x(b.spot), y2: y(b.pnl), up: b.pnl >= 0 });
      }
    }

    const inRange = (s: number) => s >= sMin && s <= sMax;
    const beDots = breakevens.filter(inRange).map((be) => ({ x: x(be), y: y(0), be }));
    const spotIn = inRange(spot);
    const mid = (min + max) / 2;

    return {
      segs,
      beDots,
      spotX: spotIn ? x(spot) : null,
      zeroY: y(0),
      yHi: y(yHi),
      yLo: y(yLo),
      yMid: y(mid),
      min,
      mid,
      max,
      sMin,
      sMax,
      padL,
      padR,
      axisY: H - 6,
    };
  }, [points, breakevens, spot, H]);

  if (!geom) {
    return <div className="chart-empty">Not enough payoff points to draw a curve.</div>;
  }

  return (
    <svg
      className="equity-chart"
      viewBox={`0 0 ${W} ${H}`}
      role="img"
      aria-label="Expiry payoff chart"
    >
      {[geom.yHi, geom.yMid, geom.yLo].map((yy, i) => (
        <line key={i} x1={geom.padL} x2={W - geom.padR} y1={yy} y2={yy} className="chart-grid" />
      ))}
      {/* zero P&L baseline */}
      <line
        x1={geom.padL}
        x2={W - geom.padR}
        y1={geom.zeroY}
        y2={geom.zeroY}
        className="chart-baseline"
      />
      {geom.segs.map((s, i) => (
        <line
          key={i}
          x1={s.x1}
          y1={s.y1}
          x2={s.x2}
          y2={s.y2}
          stroke={s.up ? "var(--up)" : "var(--down)"}
          strokeWidth={2.5}
          strokeLinecap="round"
        />
      ))}

      {/* current spot marker */}
      {geom.spotX != null ? (
        <>
          <line
            x1={geom.spotX}
            x2={geom.spotX}
            y1={geom.yHi}
            y2={geom.yLo}
            className="chart-grid"
            strokeDasharray="4 4"
          />
          <text
            x={geom.spotX}
            y={geom.yHi + 10}
            textAnchor="middle"
            className="chart-label"
          >
            spot {fmtNum(spot, 0)}
          </text>
        </>
      ) : null}

      {/* breakeven markers */}
      {geom.beDots.map((d, i) => (
        <g key={i}>
          <circle cx={d.x} cy={d.y} r={3.5} fill="var(--warn)" />
          <text x={d.x} y={d.y - 8} textAnchor="middle" className="chart-label">
            {fmtNum(d.be, 0)}
          </text>
        </g>
      ))}

      {/* y labels */}
      <text x={geom.padL - 8} y={geom.yHi + 4} textAnchor="end" className="chart-label">
        {fmtNum(geom.max, 0)}
      </text>
      <text x={geom.padL - 8} y={geom.yMid + 4} textAnchor="end" className="chart-label">
        {fmtNum(geom.mid, 0)}
      </text>
      <text x={geom.padL - 8} y={geom.yLo + 4} textAnchor="end" className="chart-label">
        {fmtNum(geom.min, 0)}
      </text>
      {/* x labels */}
      <text x={geom.padL} y={geom.axisY} textAnchor="start" className="chart-label">
        {fmtNum(geom.sMin, 0)}
      </text>
      <text x={(geom.padL + W - geom.padR) / 2} y={geom.axisY} textAnchor="middle" className="chart-label">
        {fmtNum((geom.sMin + geom.sMax) / 2, 0)}
      </text>
      <text x={W - geom.padR} y={geom.axisY} textAnchor="end" className="chart-label">
        {fmtNum(geom.sMax, 0)}
      </text>
    </svg>
  );
}
